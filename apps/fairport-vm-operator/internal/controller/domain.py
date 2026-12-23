#!/usr/bin/env python3
import sys
from pathlib import Path
from xml.dom import minidom

doc = minidom.parseString(sys.argv[sys.argv.index("--domain") + 1])
root = doc.documentElement
size = __GIB__
if size:
    root.setAttribute("xmlns:qemu", "http://libvirt.org/schemas/domain/qemu/1.0")
    commands = root.getElementsByTagName("qemu:commandline")
    cmd = commands[0] if commands else root.appendChild(doc.createElement("qemu:commandline"))
    if not any("X-PciMmio64Mb" in arg.getAttribute("value") for arg in cmd.getElementsByTagName("qemu:arg")):
        for value in ("-fw_cfg", f"name=opt/ovmf/X-PciMmio64Mb,string={size * 1024}",
                      "-global", f"q35-pcihost.pci-hole64-size={size}G"):
            cmd.appendChild(doc.createElement("qemu:arg")).setAttribute("value", value)
if "__INTERLEAVE__" == "true" and not root.getElementsByTagName("numatune"):
    nodes = Path("/sys/devices/system/node/online").read_text().strip()
    tune = root.appendChild(doc.createElement("numatune"))
    memory = tune.appendChild(doc.createElement("memory"))
    memory.setAttribute("mode", "interleave")
    memory.setAttribute("nodeset", nodes)
print(root.toxml())
