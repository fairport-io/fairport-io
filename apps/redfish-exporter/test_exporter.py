import secrets
import ssl
import threading
import unittest
from unittest.mock import Mock, patch

import yaml

import exporter


class ExporterTest(unittest.TestCase):
    def setUp(self):
        self.path = "/redfish/v1/Chassis/1/PCIeDevices"
        self.target = {"address": "192.0.2.10", "profile": "aivres"}
        self.config = dict(targets={"node1": self.target}, profiles={"aivres": {"id": "1"}},
                           enums={"Critical": -1}, timeoutSeconds=5, maxMembers=32,
                           resources={"devices": {"path": "/redfish/v1/Chassis/{id}/PCIeDevices/*",
                                                  "labels": {"slot": "Oem.Public.Location"},
                                                  "properties": ["Oem.Public.LinkWidth", "Status.Health"]}})
        self.query = "module=node1&target=192.0.2.10"

    def collect(self, get, node="node1"):
        poller = exporter.Poller(self.config, node, Mock())
        with patch("exporter.yaml.safe_load", return_value={"modules": {node: {}}}), patch("exporter.BMC") as bmc:
            bmc.return_value.get = get
            poller.poll()
        return poller.metrics().decode()

    def test_auto_detection(self):
        systems = "/redfish/v1/Systems"
        self.config["resources"] = {"host": {"path": systems + "/{system}", "properties": ["Power"]}}
        for vendor, system in [("AIVRES", "1"), (" COMPAL ", "Self"), ("Supermicro", "1")]:
            with self.subTest(vendor=vendor):
                self.config["targets"]["node1"] = {}
                self.config["profiles"] = {vendor.strip().lower(): {"system": system}}
                host = systems + "/" + system
                docs = {systems: {"Members": [{"@odata.id": systems + "/HGX_Baseboard_0"},
                                              {"@odata.id": host}]},
                        host: {"Manufacturer": vendor, "Power": 100}}
                get = Mock(side_effect=docs.__getitem__)
                for _ in range(2):
                    self.assertIn('redfish_scrape_complete{server="node1"} 1', self.collect(get))
                self.assertEqual(get.call_count, 3)

    def test_mixed_vendor_inventory(self):
        systems = "/redfish/v1/Systems"
        self.config["profiles"] = {
            "dell": {"system": "System.Embedded.1", "aliases": ["Dell Inc."]},
            "hpe": {"system": "1", "aliases": ["Hewlett Packard Enterprise"]},
            "lenovo": {"system": "1"},
            "cisco": {"system": "auto", "aliases": ["Cisco Systems Inc"]},
        }
        self.config["resources"] = {"inventory": {
            "path": systems + "/{system}/Storage",
            "paths": {"cisco": systems + "/{system}/PCIeDevices"},
            "properties": ["Members@odata.count"]}}
        for node, vendor, system in [
            ("d1", " Dell Inc. ", "System.Embedded.1"),
            ("h1", "Hewlett Packard Enterprise", "1"),
            ("l1", "LENOVO", "1"),
            ("c1", "Cisco Systems Inc", "RACK01"),
            ("c2", "Cisco", "RACK02"),
        ]:
            self.config["targets"][node] = {}
            path = systems + "/" + system
            resource = path + ("/PCIeDevices" if node.startswith("c") else "/Storage")
            docs = {systems: {"Members": [{"@odata.id": path + "/"}]},
                    path: {"Manufacturer": vendor}, resource: {"Members": []}}
            for _ in range(2):
                data = self.collect(docs.__getitem__, node)
                self.assertIn(f'redfish_scrape_complete{{server="{node}"}} 1', data)
                self.assertIn(f'path="{resource}"', data)
        self.assertEqual(self.config["profiles"]["cisco"]["system"], "auto")

    def test_unknown_vendor_logs_and_retries(self):
        del self.target["profile"]
        host = "/redfish/v1/Systems/1"
        get = Mock(side_effect={"/redfish/v1/Systems": {"Members": [{"@odata.id": host}]},
                                host: {"Manufacturer": "UnknownCorp"}}.__getitem__)
        for _ in range(2):
            with self.assertLogs(level="ERROR") as logs:
                data = self.collect(get)
            self.assertIn("node1: unsupported Redfish vendor 'UnknownCorp'", logs.output[0])
            self.assertIn('redfish_up{server="node1"} 0', data)
            self.assertIn('redfish_scrape_complete{server="node1"} 0', data)
        self.assertEqual(get.call_count, 4)

    def test_inventory(self):
        uri = self.path + "/PCIe4"
        self.config["resources"]["count"] = {"path": self.path, "properties": ["Members@odata.count"]}
        get = Mock(side_effect={self.path: {"Members": [{"@odata.id": uri}]},
                                uri: {"Oem": {"Public": {"Location": "GPU3", "LinkWidth": "X16"}},
                                      "Status": {"Health": "Critical"}}}.__getitem__)
        data = self.collect(get)
        self.assertEqual(get.call_count, 2)
        self.assertIn('property="Members@odata.count",server="node1"} 1.0', data)
        self.assertIn('property="Oem.Public.LinkWidth",server="node1",slot="GPU3"} 16.0', data)
        self.assertIn('slot="GPU3"} -1.0', data)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', data)

    def test_gpu_readings(self):
        root = "/redfish/v1/Systems/NV/Processors"
        self.config["resources"]["pcieDevices"] = self.config["resources"].pop("devices")
        self.config["resources"].update({
            "gpu": {"path": root + "/*", "powerPaths": {"aivres": "/power/{gpu}"}},
            "thermal": {"path": "/thermal", "arrays": {"Temperatures": {
                "labels": {"sensor": "Name"}, "properties": ["ReadingCelsius"]}}}})
        docs = {root: {"Members": [{"@odata.id": root + "/GPU1"}, {"@odata.id": root + "/GPU0"}]},
                root + "/GPU0": {"Name": "GPU0", "Model": "B300", "Status": {"Health": "OK", "State": "Enabled"}},
                root + "/GPU1": {"Name": "GPU1"},
                self.path: {"Members": [{"@odata.id": self.path + "/PCIe4"}]},
                self.path + "/PCIe4": {"Oem": {"Public": {"Location": "GPU0", "LinkWidth": "X16"}}},
                "/thermal": {"Temperatures": [{"Name": "GPU0" + suffix, "ReadingCelsius": value}
                                              for suffix, value in [("_Temp", 70), ("_Mem_Temp", 64), ("_Tlimit_Temp", 18)]]},
                "/power/GPU0": {"Reading": 1054, "ReadingUnits": "W"}}

        def fetch(path):
            if path == "/power/GPU1":
                raise ValueError("unavailable")
            return docs[path]

        data = self.collect(fetch)
        for reading, value in [("Core °C", 70), ("Memory °C", 64), ("Tlimit °C", 18),
                               ("PCIe lanes", 16), ("Power W", 1054)]:
            self.assertIn('redfish_gpu_reading{gpu="GPU0",health="OK",model="B300",'
                          f'reading="{reading}",server="node1",state="Enabled"}} {value}.0', data)
        self.assertIn('redfish_gpu_reading{gpu="GPU1",reading="Core °C",server="node1"} NaN', data)
        self.assertEqual(data.count("redfish_gpu_reading"), 6)
        self.assertIn('redfish_scrape_complete{server="node1"} 0', data)

    @patch("exporter.time.time", return_value=123)
    def test_network_ports(self, clock):
        path = "/redfish/v1/Chassis/1/NetworkAdapters"
        adapter = path + "/card0"
        ports = adapter + "/NetworkPorts"
        links = [{"@odata.id": ports + "/" + str(i)} for i in range(1, 5)]
        spec = {"path": path + "/*", "ports": True}
        self.config["resources"] = {"network": spec}
        docs = {path: {"Members": [{"@odata.id": adapter}]},
                adapter: {"Oem": {"Public": {"NetworkPorts": links}}},
                ports + "/1": {"LinkStatus": "Up", "Oem": {"Public": {"LinkSpeed": "100 Gbps"}}},
                ports + "/2": {"LinkStatus": "Down", "CurrentSpeedGbps": 100},
                ports + "/3": {"LinkStatus": None},
                ports + "/4": {"LinkStatus": "LinkUp", "CurrentLinkSpeedMbps": 25000}}
        data = self.collect(docs.__getitem__)
        self.assertIn('redfish_port_scrape_complete{server="node1"} 1', data)
        self.assertIn('redfish_port_count{server="node1"} 4', data)
        for index, state in enumerate([1, 0, -1, 1], 1):
            self.assertIn(f'redfish_port_link_up{{adapter="card0",port="{index}",server="node1"}} {state}', data)
        self.assertEqual(data.count("redfish_port_speed_mbps"), 2)
        self.assertIn('port="1",server="node1"} 100000', data)
        self.assertIn('port="4",server="node1"} 25000', data)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', data)

        docs[adapter] = {"Ports": {"@odata.id": ports}}
        docs[ports] = {"Members": links}
        invalid = self.collect(docs.__getitem__)
        self.assertIn('redfish_port_scrape_complete{server="node1"} 0', invalid)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', invalid)
        self.assertNotIn("redfish_port_link_up", invalid)
        docs[adapter] = {"NetworkPorts": {"@odata.id": ports}}
        self.assertEqual(self.collect(docs.__getitem__), data)

        def failed_port(uri):
            if uri == ports + "/1":
                raise ConnectionError
            return docs[uri]

        partial = self.collect(failed_port)
        self.assertIn('redfish_port_count{server="node1"} 4', partial)
        self.assertIn('redfish_port_link_up{adapter="card0",port="1",server="node1"} -1', partial)
        self.assertIn('port="4",server="node1"} 25000', partial)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', partial)
        self.assertIn('redfish_port_scrape_complete{server="node1"} 0', partial)

        def timeout(uri):
            if uri == ports + "/1":
                raise exporter.StopScrape
            return docs[uri]

        expired = self.collect(timeout)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', expired)
        self.assertIn('redfish_port_scrape_complete{server="node1"} 0', expired)
        self.assertIn('redfish_port_count{server="node1"} 4', expired)
        self.config["maxMembers"] = 2
        invalid = self.collect(docs.__getitem__)
        self.assertIn('redfish_port_scrape_complete{server="node1"} 0', invalid)
        self.assertIn('redfish_scrape_complete{server="node1"} 1', invalid)
        self.assertNotIn("redfish_port_link_up", invalid)
        spec["ports"] = False
        get = Mock(side_effect=docs.__getitem__)
        self.assertNotIn("redfish_port_", self.collect(get))
        self.assertEqual(get.call_count, 2)

    def test_paginated_inventory(self):
        first, second = self.path + "/a", self.path + "/b"
        page = self.path + "?$skip=1"
        docs = {self.path: {"Members": [{"@odata.id": first}], "Members@odata.count": 2,
                            "Members@odata.nextLink": page},
                page: {"Members": [{"@odata.id": second}]}, first: {}, second: {}}
        self.assertEqual(self.collect(docs.__getitem__).count("redfish_member_info"), 2)
        docs[page]["Members"][0]["@odata.id"] = first
        self.assertIn('redfish_scrape_complete{server="node1"} 0', self.collect(docs.__getitem__))

    def test_incomplete_or_foreign(self):
        for doc in [{"Members": [{"@odata.id": "https://foreign/"}]},
                    {"Members": [], "Members@odata.count": 5}]:
            get = Mock(return_value=doc)
            self.assertIn('redfish_scrape_complete{server="node1"} 0', self.collect(get))
            get.assert_called_once()

    def test_logs_and_arrays(self):
        self.config["resources"] = {
            "sel": {"path": "/log", "severities": ["Critical", "Warning"]},
            "thermal": {"path": "/thermal", "arrays": {"Fans": {"properties": ["Reading"]}}}}
        data = self.collect({"/log": {"Members@odata.nextLink": "/next", "Members": [
            {"Severity": "Critical", "Created": "2025-01-01T00:00:00Z", "Message": "sensitive"}]},
            "/thermal": {"Fans": [{"Reading": 3100}, {"Reading": None}]}}.__getitem__)
        self.assertIn('severity="Critical"} 1\n', data)
        self.assertIn('severity="Warning"} 0\n', data)
        self.assertIn("1735689600", data)
        self.assertIn('redfish_events_partial{path="/log",server="node1"} 1', data)
        self.assertNotIn("sensitive", data)
        self.assertEqual(data.count("Reading"), 1)

    def poller(self):
        credentials = Mock()
        credentials.read_text.return_value = "modules: {node1: {}}"
        return exporter.Poller(self.config, "node1", credentials)

    @patch("exporter.BMC")
    def test_cached_scrapes_and_secret_rotation(self, bmc):
        poller = self.poller()
        workers = {"node1": poller}
        self.assertEqual(exporter.scrape(self.config, self.query + "1", workers)[0], 400)
        self.assertIn(b'redfish_up{server="node1"} 0', exporter.scrape(self.config, self.query, workers)[1])
        bmc.return_value.get.return_value = {"Members": []}
        for count in (1, 2):
            module = {"user": "fpreadonly", "pass": secrets.token_hex(8)}
            poller.credentials.read_text.return_value = yaml.safe_dump({"modules": {"node1": module}})
            poller.poll()
            bmc.assert_called_with(self.target, module, 5, insecure=False)
            for _ in range(3):
                code, data = exporter.scrape(self.config, self.query, workers)
                self.assertEqual(code, 200)
                self.assertIn(b'redfish_up{server="node1"} 1', data)
                self.assertNotIn(module["pass"].encode(), data)
            self.assertEqual(bmc.return_value.get.call_count, count)
            self.assertEqual(bmc.return_value.conn.close.call_count, count)

    @patch("exporter.BMC")
    @patch("exporter.time.monotonic")
    def test_intervals_and_profile_filter(self, clock, bmc):
        self.config["resources"] = {name: {"path": "/" + name} for name in
                                    ("thermal", "gpu", "network", "pcie", "sel", "other")}
        self.config["resources"]["sel"]["severities"] = ["Critical"]
        self.config["resources"]["other"]["profiles"] = ["dell"]
        get = bmc.return_value.get
        get.return_value = {"Members": []}
        poller = self.poller()
        for now, count in [(0, 5), (30, 1), (60, 2), (300, 4), (1800, 5)]:
            clock.return_value = now
            get.reset_mock()
            self.assertTrue(poller.poll())
            self.assertEqual(get.call_count, count)
            self.assertIn(b'redfish_scrape_complete{server="node1"} 1', poller.metrics())

    @patch("exporter.BMC")
    @patch("exporter.time.monotonic")
    def test_stale_and_failed_health(self, clock, bmc):
        clock.return_value = 0
        poller = self.poller()
        bmc.return_value.get.return_value = {"Members": []}
        with patch("exporter.time.time", return_value=123):
            poller.poll()
        clock.return_value = 61
        self.assertNotIn(b"redfish_resource_up", poller.metrics())
        self.assertIn(b'redfish_up{server="node1"} 0', poller.metrics())
        bmc.return_value.get.side_effect = TimeoutError
        self.assertFalse(poller.poll())
        self.assertIn(b'redfish_up{server="node1"} 0', poller.metrics())
        self.assertIn(b'redfish_last_success_timestamp_seconds{group="health",server="node1"} 123', poller.metrics())

    @patch("exporter.BMC")
    def test_health_available_during_slow_inventory(self, bmc):
        self.config["resources"] = {"system": {"path": "/host"}, "pcie": {"path": "/cards"},
                                    "network": {"path": "/adapters"}}
        poller = self.poller()

        def get(path):
            if path == "/host":
                return {}
            self.assertEqual(path, "/cards")
            self.assertIn(b'redfish_up{server="node1"} 1', poller.metrics())
            self.assertIn(b'redfish_scrape_complete{server="node1"} 0', poller.metrics())
            raise TimeoutError

        bmc.return_value.get.side_effect = get
        self.assertTrue(poller.poll())
        self.assertEqual(bmc.return_value.get.call_count, 2)
        self.assertIn(b'redfish_scrape_complete{server="node1"} 0', poller.metrics())

    @patch("exporter.BMC")
    @patch("exporter.time.monotonic")
    def test_slow_inventory_defers_remaining_work(self, clock, bmc):
        self.config["resources"] = {"system": {"path": "/host"}, "pcie": {"path": "/cards"},
                                    "network": {"path": "/adapters"}}
        poller = self.poller()
        clock.return_value = 0
        paths = []

        def get(path):
            paths.append(path)
            if path == "/cards":
                clock.return_value = 35
            return {}

        bmc.return_value.get.side_effect = get
        poller.poll()
        poller.poll()
        self.assertEqual(paths, ["/host", "/cards", "/host", "/adapters"])

    @patch("exporter.time.sleep", side_effect=[None] * 5 + [StopIteration])
    def test_backoff_and_recovery(self, sleep):
        poller = self.poller()
        poller.poll = Mock(side_effect=[False, False, False, False, True])
        with self.assertRaises(StopIteration):
            poller.run(threading.Lock())
        delays = [c.args[0] for c in sleep.call_args_list]
        self.assertEqual(delays[1:5], [60, 120, 240, 300])
        self.assertLessEqual(delays[-1], 30)

    def test_tls_verification_requires_explicit_opt_out(self):
        module = {"user": "fpreadonly", "pass": secrets.token_hex(8)}
        with patch("exporter.http.client.HTTPSConnection") as connection:
            for flag in (False, "false", True):
                exporter.BMC(self.target, module, 5, insecure=flag)
                context = connection.call_args.kwargs["context"]
                self.assertEqual(context.check_hostname, flag is not True)
                self.assertEqual(context.verify_mode, ssl.CERT_NONE if flag is True else ssl.CERT_REQUIRED)

    def test_wrong_pin_blocks_auth(self):
        self.target["fingerprint"] = "0" * 64
        client = exporter.BMC(self.target, {"user": "fpreadonly", "pass": secrets.token_hex(8)}, 5, insecure=True)
        client.conn = Mock()
        client.conn.sock = None
        sock = Mock()
        sock.getpeercert.return_value = b"untrusted"
        client.conn.connect.side_effect = lambda: setattr(client.conn, "sock", sock)
        self.assertRaises(exporter.StopScrape, client.get, self.path)
        client.conn.request.assert_not_called()
