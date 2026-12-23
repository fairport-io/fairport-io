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
	must(os.Mkdir(root+"/groups/gpu/devices/peer", 0755))
	inv, err = Scan(root)
	must(err)
	if inv.Devices[0].Isolated {
		t.Fatal("shared IOMMU group accepted")
	}
}
