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
        exporter.locks = {"node1": threading.Lock()}

    def collect(self, get):
        return "".join(exporter.collect(self.config, "node1", get))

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
                data = "".join(exporter.collect(self.config, node, docs.__getitem__))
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

    def test_target_and_secret_rotation(self):
        credentials = Mock()
        self.assertEqual(exporter.scrape(self.config, self.query + "1", credentials)[0], 400)
        credentials.read_text.return_value = "modules: {}"
        self.assertEqual(exporter.scrape(self.config, self.query, credentials)[0], 503)
        with patch("exporter.BMC") as bmc:
            bmc.return_value.get.return_value = {"Members": []}
            for _ in range(2):
                module = {"user": "fpreadonly", "pass": secrets.token_hex(8)}
                credentials.read_text.return_value = yaml.safe_dump({"modules": {"node1": module}})
                code, data = exporter.scrape(self.config, self.query, credentials)
                self.assertEqual(code, 200)
                bmc.assert_called_with(self.target, module, 5, insecure=False)
                self.assertNotIn(module["pass"].encode(), data)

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
