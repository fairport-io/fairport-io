package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScan(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) { must(os.WriteFile(path, []byte(text), 0600)) }
	for i, name := range []string{"gpu", "management", "network"} {
		path := filepath.Join(root, "bus/pci/devices", name)
		must(os.MkdirAll(path, 0755))
		group := filepath.Join(root, "groups", name)
		must(os.MkdirAll(group+"/devices/"+name, 0755))
		must(os.Symlink(group, path+"/iommu_group"))
		must(os.Symlink("/drivers/vfio-pci", path+"/driver"))
		write(path+"/vendor", "0xabcd")
		write(path+"/device", "0x1234")
		write(path+"/class", "0x020700")
		if i == 0 {
			write(path+"/class", "0x030200")
			write(path+"/device", "0xcdef")
		}
		if i == 1 {
			write(path+"/vpd", ":SMDL=SW_MNG:")
		}
	}
	must(os.MkdirAll(root+"/class/infiniband/port0", 0755))
	inv, err := Scan(root)
	must(err)
	if len(inv.Devices) != 3 || inv.Devices[0].Selector != "ABCD:CDEF" || !inv.Devices[0].Isolated || inv.Devices[0].Role != "gpu" || inv.Devices[1].Role != "fabric" || inv.Devices[2].Role != "network" || len(inv.RDMA) != 1 {
		t.Fatal(inv)
	}
	vf := root + "/bus/pci/devices/network"
	pf := root + "/physical"
	must(os.Mkdir(pf, 0755))
	must(os.Symlink(pf, vf+"/physfn"))
	write(vf+"/class", "0x020000")
	write(pf+"/class", "0x020000")
	write(pf+"/vendor", "0xabcd")
	inv, err = Scan(root)
	must(err)
	if d := inv.Devices[2]; d.Role != "ethernetVF" || !d.Isolated {
		t.Fatal(d)
	}
	must(os.Mkdir(root+"/groups/network/devices/peer", 0755))
	must(os.Mkdir(root+"/groups/gpu/devices/peer", 0755))
	inv, err = Scan(root)
	must(err)
	if inv.Devices[0].Isolated || inv.Devices[2].Isolated {
		t.Fatal("shared IOMMU group accepted")
	}
}
