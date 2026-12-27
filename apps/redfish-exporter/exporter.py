"""Read-only Redfish multi-target Prometheus exporter."""
import base64
import hashlib
import http.client
import json
import logging
import math
import random
import re
import ssl
import threading
import time
from dataclasses import dataclass
from datetime import datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

import yaml


class StopScrape(Exception):
    pass


class BMC:
    def __init__(self, target, module, timeout, insecure=False):
        self.deadline = time.monotonic() + timeout
        self.pin = target.get("fingerprint")
        context = ssl.create_default_context()
        if self.pin or insecure is True:
            context.check_hostname = False
            context.verify_mode = ssl.CERT_NONE
        self.conn = http.client.HTTPSConnection(target["address"], context=context)
        auth = (module["user"] + ":" + module["pass"]).encode()
        self.headers = {"Authorization": "Basic " + base64.b64encode(auth).decode()}

    def get(self, path):
        if not re.fullmatch(r"/redfish/v1/[A-Za-z0-9_:./~-]*(?:\?\$skip=\d+(?:&\$top=\d+)?)?", path) or ".." in path:
            raise ValueError("invalid resource path")
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise StopScrape
        conn = self.conn
        conn.timeout = min(remaining, 29)
        if not conn.sock:
            conn.connect()
            if self.pin and hashlib.sha256(conn.sock.getpeercert(True)).hexdigest() != self.pin:
                conn.close()
                raise StopScrape
        conn.sock.settimeout(conn.timeout)
        conn.request("GET", path, headers=self.headers)
        response = conn.getresponse()
        data = response.read(8 * 1024 * 1024 + 1)
        if response.status in (401, 429) or len(data) > 8 * 1024 * 1024:
            raise StopScrape
        if response.status != 200:
            raise ValueError("resource unavailable")
        doc = json.loads(data)
        if not isinstance(doc, dict) or "error" in doc:
            raise ValueError("invalid Redfish response")
        return doc


def field(doc, key):
    if key in doc:
        return doc[key]
    value = doc
    for part in key.split("."):
        if not isinstance(value, dict):
            return None
        value = value.get(part)
    return value


def number(value, enums):
    if isinstance(value, str):
        value = enums.get(value, re.sub(r"^(?:[xX]|Gen)(?=[0-9])", "", value))
    try:
        n = float(value)
        return n if math.isfinite(n) else None
    except (TypeError, ValueError, OverflowError):
        return None


def pages(path, doc, fetch, limit):
    if not isinstance(doc["Members"], list):
        raise ValueError("invalid collection")
    rows = list(doc["Members"])
    seen = set()
    page = doc
    while len(seen) + 1 < limit:
        link = page.get("Members@odata.nextLink")
        # Aivres sometimes sends a sentinel string instead of omitting nextLink.
        if link in (None, "", "No need for next link"):
            break
        if not link.startswith(path + "?") or link in seen:
            raise ValueError("invalid next link")
        seen.add(link)
        page = fetch(link)
        rows.extend(page["Members"])
    more = page.get("Members@odata.nextLink") not in (None, "", "No need for next link")
    return rows, more or doc.get("Members@odata.count", len(rows)) > len(rows)


def events(entries, partial, severities, emit):
    if any(not x.get("Severity") for x in entries):
        raise ValueError("missing event details")
    emit("events_partial", int(partial))
    for severity in severities:
        matches = [x for x in entries if x["Severity"] == severity]
        emit("events", len(matches), severity=severity)
        times = []
        for item in matches:
            try:
                date = datetime.fromisoformat(item["Created"].replace("Z", "+00:00"))
                if date.tzinfo:
                    times.append(date.timestamp())
            except (KeyError, ValueError, AttributeError):
                continue
        if times:
            emit("event_latest_timestamp_seconds", max(times), severity=severity)


def detect_profile(server, profiles, fetch, override=None):
    systems = "/redfish/v1/Systems"
    try:
        for member in fetch(systems)["Members"]:
            path = member["@odata.id"].rstrip("/")
            if not re.fullmatch(systems + r"/[A-Za-z0-9_.~-]+", path):
                raise ValueError("invalid system link")
            system = path.rsplit("/", 1)[1]
            # NVIDIA baseboards can precede the host in the Systems collection.
            if system == "NV" or system.startswith("HGX_Baseboard_"):
                continue
            name = override
            if not name:
                vendor = fetch(path).get("Manufacturer")
                if not isinstance(vendor, str) or not vendor.strip():
                    continue
                manufacturer = vendor.strip().casefold()
                for key, profile in profiles.items():
                    aliases = profile.get("aliases", [])
                    if manufacturer == key or any(manufacturer == alias.casefold() for alias in aliases):
                        name = key
                        break
                else:
                    logging.error("%s: unsupported Redfish vendor %r", server, vendor[:96])
                    raise StopScrape
            if profiles[name]["system"] not in (system, "auto"):
                logging.error("%s: unsupported Redfish system %r for %s", server, system, name)
                raise StopScrape
            return name, system
    except (ValueError, KeyError, AttributeError, TypeError):
        logging.error("%s: failed to read Redfish system inventory", server)
        raise StopScrape
    logging.error("%s: no Redfish host manufacturer found", server)
    raise StopScrape


def port_paths(adapter, doc, fetch, limit):
    # Aivres advertises empty standard collections even when OEM port links exist.
    links = field(doc, "Oem.Public.NetworkPorts")
    if not links:
        for name in ("Ports", "NetworkPorts"):
            path = (doc.get(name) or {}).get("@odata.id")
            if not path:
                continue
            if path.rstrip("/") != adapter + "/" + name:
                raise ValueError("foreign port collection")
            links, partial = pages(path, fetch(path), fetch, 8)
            if partial:
                raise ValueError("incomplete port collection")
            if links:
                break
    paths = [link["@odata.id"] for link in links or []]
    if len(paths) > limit or len(set(paths)) != len(paths):
        raise ValueError("invalid port count")
    for path in paths:
        if not re.fullmatch(re.escape(adapter) + r"/(?:NetworkPorts|Ports)/[A-Za-z0-9_.:~-]+", path):
            raise ValueError("foreign port")
    return paths


def port_speed_mbps(doc):
    for key, factor in (("CurrentSpeedGbps", 1000), ("CurrentLinkSpeedMbps", 1)):
        value = number(doc.get(key), {})
        if value is not None and value > 0:
            return value * factor
    speed = field(doc, "Oem.Public.LinkSpeed")
    match = re.fullmatch(r"([0-9]+(?:\.[0-9]+)?)\s*([GM])bps", str(speed), re.I)
    if match:
        return float(match[1]) * (1000 if match[2].upper() == "G" else 1)


def collect_ports(adapters, fetch, emit, limit):
    complete = True
    inventory = {}
    remaining = limit
    for adapter, doc in adapters.items():
        try:
            ports = port_paths(adapter, doc, fetch, remaining)
        except (ValueError, TypeError, KeyError, AttributeError, OSError, http.client.HTTPException):
            complete = False
            continue
        remaining -= len(ports)
        if ports:
            inventory[adapter] = ports
    if inventory:
        emit("port_count", sum(map(len, inventory.values())))
    for adapter, ports in inventory.items():
        labels = dict(adapter=adapter.rsplit("/", 1)[-1])
        model = adapters[adapter].get("Model")
        if isinstance(model, str) and model.isprintable() and len(model) <= 96:
            labels["model"] = model
        for path in ports:
            labels["port"] = path.rsplit("/", 1)[-1]
            try:
                port = fetch(path)
            except (ValueError, OSError, http.client.HTTPException):
                complete = False
                port = {}
            state = port.get("LinkStatus")
            link = 1 if state in ("Up", "LinkUp") else 0 if state in ("Down", "LinkDown") else -1
            emit("port_link_up", link, **labels)
            speed = port_speed_mbps(port)
            if link == 1 and speed:
                emit("port_speed_mbps", speed, **labels)
    return complete


@dataclass
class Snapshot:
    samples: dict
    up: bool
    complete: bool
    readings: dict
    updated: float = 0
    last_success: float = 0
    stopped: bool = False

    def fresh(self, group, now):
        return now - self.updated < 2 * INTERVALS[group]


def collect(config, server, get, resources, previous):
    target = config["targets"][server]
    samples = {}
    cache = {}
    adapters = {}
    gpus = {}
    readings = {}

    def emit(metric, value, **labels):
        key = (metric, tuple(sorted(dict(server=server, **labels).items())))
        samples[key] = min(samples.get(key, value), value) if metric == "resource_up" else value

    def fetch(path):
        if path not in cache:
            try:
                cache[path] = get(path)
            except TimeoutError as exc:
                raise StopScrape from exc
        return cache[path]

    def properties(doc, path, spec, **labels):
        for key, source in spec.get("labels", {}).items():
            if not re.fullmatch("[a-z][a-z0-9_]*", key) or key in ("server", "path", "property", "member", "array"):
                raise ValueError("invalid label")
            value = field(doc, source)
            if isinstance(value, (str, int)) and len(str(value)) <= 96 and str(value).isprintable():
                labels[key] = str(value)
        if spec.get("path", "").endswith("/*"):
            emit("member_info", 1, path=path, **labels)
        for prop in spec.get("properties", []):
            value = number(field(doc, prop), config["enums"])
            if value is not None:
                emit("resource", value, path=path, property=prop, **labels)
                if prop == "ReadingCelsius" and "sensor" in labels:
                    readings[labels["sensor"]] = value
                if prop in ("Oem.Public.LinkWidth", "PCIeInterface.LanesInUse") and "slot" in labels:
                    readings[labels["slot"] + "_Lanes"] = value

    up = False
    complete = True
    try:
        profiles = config["profiles"]
        profile = target.get("profile")
        paths = profiles.get(profile, {})
        if not profile or paths.get("system") == "auto":
            if "_detected" not in target:
                target["_detected"] = detect_profile(server, profiles, fetch, profile)
            profile, system = target["_detected"]
            paths = dict(profiles[profile], system=system)
        for name, spec in resources.items():
            if not spec.get("enabled", True) or profile not in spec.get("profiles", [profile]):
                continue
            path = spec.get("paths", {}).get(profile, spec["path"]).format(**paths)
            members = path.endswith("/*")
            if members:
                path = path[:-2]
            ok = False
            try:
                doc = fetch(path)
                up = True
                if "Members" in doc and not doc.get("Members@odata.nextLink"):
                    doc.setdefault("Members@odata.count", len(doc["Members"]))
                if "severities" in spec:
                    entries, partial = pages(path, doc, fetch, spec.get("maxPages", 1))
                    events(entries, partial, spec["severities"],
                           lambda m, v, **kw: emit(m, v, path=path, **kw))
                elif members:
                    links, partial = pages(path, doc, fetch, spec.get("maxPages", 8))
                    if (partial or len(links) > config["maxMembers"]
                            or len({x["@odata.id"] for x in links}) != len(links)):
                        raise ValueError("incomplete collection")
                    for link in links:
                        uri = link["@odata.id"]
                        if not uri.casefold().startswith(path.casefold() + "/"):
                            raise ValueError("foreign member")
                        member = fetch(uri)
                        properties(member, uri, spec)
                        if name == "gpu" and re.fullmatch(r"GPU[0-9]+", str(member.get("Name"))):
                            gpus[member["Name"]] = (member, spec.get("powerPaths", {}).get(profile))
                        if spec.get("ports"):
                            adapters[uri] = member
                        for suffix, fields in spec.get("children", {}).items():
                            child = uri + "/" + suffix
                            properties(fetch(child), child, fields)
                else:
                    properties(doc, path, spec)
                    for group, fields in spec.get("arrays", {}).items():
                        for i, row in enumerate(doc.get(group) or []):
                            properties(row, path, fields, array=group, member=str(row.get("MemberId", i)))
                ok = True
            except (ValueError, TypeError, KeyError, AttributeError):
                complete = False
            finally:
                emit("resource_up", int(ok), path=path)
        for device, (doc, power_path) in gpus.items():
            labels = {"gpu": device}
            for key, source in (("model", "Model"), ("health", "Status.Health"), ("state", "Status.State")):
                value = field(doc, source)
                if isinstance(value, str) and value.isprintable() and len(value) <= 96:
                    labels[key] = value
            for suffix, column in (("Temp", "Core °C"), ("Mem_Temp", "Memory °C"),
                                   ("Tlimit_Temp", "Tlimit °C"), ("Lanes", "PCIe lanes")):
                key = device + "_" + suffix
                value = readings.get(key, previous.get(key))
                # Keep an inventory row even if no thermal or PCIe sensor is available.
                if value is not None or suffix == "Temp":
                    emit("gpu_reading", value if value is not None else "NaN", reading=column, **labels)
            if power_path:
                try:
                    sensor = fetch(power_path.format(gpu=device))
                    watts = number(sensor.get("Reading"), {})
                    if sensor.get("ReadingUnits") == "W" and watts is not None:
                        emit("gpu_reading", watts, reading="Power W", **labels)
                except (ValueError, OSError, http.client.HTTPException):
                    complete = False
    except (StopScrape, OSError, http.client.HTTPException):
        return Snapshot(samples, up, False, readings, stopped=True)
    else:
        if adapters:
            try:
                ports_complete = collect_ports(adapters, fetch, emit, config["maxMembers"])
            except StopScrape:
                ports_complete = False
            emit("port_scrape_complete", int(ports_complete))
        if not samples:
            return None  # No resources apply to this profile.
    return Snapshot(samples, up, up and complete, readings)


def render(samples):
    for (metric, labels), value in sorted(samples.items()):
        tags = ",".join(f"{k}={json.dumps(v, ensure_ascii=False)}" for k, v in labels)
        yield f"redfish_{metric}{{{tags}}} {value}\n"


INTERVALS = {"health": 30, "inventory": 1800, "gpu": 60, "events": 300, "network": 300}


def group_for(name, spec):
    if "severities" in spec:
        return "events"
    if name in ("pcie", "pcieDevices", "pcieSlots", "processors", "storage", "memory"):
        return "inventory"
    if spec.get("ports") or name == "network":
        return "network"
    return "gpu" if name == "gpu" else "health"


class Poller:
    def __init__(self, config, server, credentials):
        self.config = config
        self.server = server
        self.credentials = credentials
        self.groups = {name: {} for name in INTERVALS}
        for name, spec in config["resources"].items():
            if spec.get("enabled", True):
                self.groups[group_for(name, spec)][name] = spec
        self.groups = {k: v for k, v in self.groups.items() if v}
        self.due = dict.fromkeys(self.groups, 0)
        self.state = {}
        self.lock = threading.Lock()

    def publish(self, group, result):
        result.updated = time.monotonic()
        ports_ok = all(v for (metric, _), v in result.samples.items() if metric == "port_scrape_complete")
        if result.complete and ports_ok:
            result.last_success = time.time()
        elif group in self.state:
            result.last_success = self.state[group].last_success
        with self.lock:
            self.state[group] = result

    def poll(self, start=None):
        if start is None:
            start = time.monotonic()
        target = self.config["targets"][self.server]
        module = yaml.safe_load(self.credentials.read_text())["modules"][target.get("module", self.server)]
        bmc = BMC(target, module, self.config["timeoutSeconds"],
                  insecure=self.config.get("tls", {}).get("insecureSkipVerify", False))
        try:
            for group, resources in self.groups.items():
                if group not in self.due or start < self.due[group]:
                    continue
                previous = {}
                if group == "gpu":
                    for source in ("health", "inventory"):
                        data = self.state.get(source)
                        if data and data.fresh(source, time.monotonic()):
                            previous.update(data.readings)
                result = collect(self.config, self.server, bmc.get, resources, previous)
                if result is None:
                    with self.lock:
                        self.due.pop(group)
                    continue
                self.publish(group, result)
                if group != "health":
                    self.due[group] = start + INTERVALS[group]
                if result.stopped or not result.up:
                    # Optional reads have their own retry interval. Keep health on schedule.
                    return group != "health" and "health" in self.due
                if group != "health" and time.monotonic() - start >= INTERVALS["health"]:
                    break
            return True
        finally:
            bmc.conn.close()

    def run(self, address_lock):
        interval = INTERVALS["health"]
        backoff = 0
        time.sleep(random.uniform(0, interval))
        while True:
            start = time.monotonic()
            try:
                with address_lock:
                    ok = self.poll(start)
            except Exception as exc:
                logging.error("%s: poll failed (%s)", self.server, type(exc).__name__)
                self.publish("health", Snapshot({}, False, False, {}))
                ok = False
            backoff = 0 if ok else min(300, max(2 * interval, backoff * 2))
            time.sleep(backoff or max(1, interval - (time.monotonic() - start)))

    def metrics(self):
        samples = {}
        labels = (("server", self.server),)
        now = time.monotonic()
        complete = True
        up = False
        with self.lock:
            for group in self.due:
                status = self.state.get(group)
                key = ("last_success_timestamp_seconds", (("group", group),) + labels)
                samples[key] = status.last_success if status else 0
                if not status or not status.fresh(group, now):
                    complete = False
                    continue
                if group == "health" or "health" not in self.due:
                    up |= status.up
                complete &= status.complete
                samples.update(status.samples)
        samples["up", labels] = int(up)
        samples["scrape_complete", labels] = int(up and complete)
        return "".join(render(samples)).encode()


def scrape(config, query, pollers):
    args = parse_qs(query)
    server = args.get("module", [""])[0]
    target = config["targets"].get(server)
    if not target or args.get("target") != [target["address"]]:
        return 400, b"Unknown module or target\n"
    return 200, pollers[server].metrics()


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/metrics":
            code, body = 200, b"redfish_exporter_up 1\n"
        elif url.path == "/redfish":
            code, body = scrape(config, url.query, pollers)
        else:
            self.send_error(404)
            return
        self.send_response(code)
        self.send_header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    config = json.loads(Path("/config/exporter.json").read_text())
    pollers = {name: Poller(config, name, Path("/credentials/config.yml")) for name in config["targets"]}
    locks = {}
    for name, poller in pollers.items():
        lock = locks.setdefault(config["targets"][name]["address"], threading.Lock())
        threading.Thread(target=poller.run, args=(lock,), daemon=True).start()
    ThreadingHTTPServer(("", 9610), Handler).serve_forever()
