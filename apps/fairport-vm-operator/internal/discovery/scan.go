package discovery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func Scan(sys string) (api.Inventory, error) {
	var inv api.Inventory
	root := filepath.Join(sys, "bus/pci/devices")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		return inv, fmt.Errorf("cannot enumerate PCI bus")
	}
	unsafe := strings.Contains(read("/proc/cmdline"), "pcie_acs_override")
	for _, opt := range []string{"vfio/parameters/enable_unsafe_noiommu_mode", "vfio_iommu_type1/parameters/allow_unsafe_interrupts"} {
		v := read(filepath.Join(sys, "module", opt))
		unsafe = unsafe || v == "Y" || v == "1"
	}
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		class := read(path + "/class")
		if len(class) != 8 {
			return inv, fmt.Errorf("cannot read PCI class for %s", e.Name())
		}
		driver, _ := os.Readlink(path + "/driver")
		d := api.HostDevice{Address: e.Name(), NUMA: -1}
		if driver != "" {
			d.Driver = filepath.Base(driver)
		}
		switch {
		case class[:6] == "0x0302" || class[:6] == "0x0300" && read(path+"/boot_vga") == "0":
			d.Role = "gpu"
		case class[:6] == "0x0207":
			d.Role = "network"
			// A fabric management bridge can share its product ID with an ordinary NIC.
			if data, err := os.ReadFile(path + "/vpd"); err == nil && bytes.Contains(data, []byte(":SMDL=SW_MNG:")) {
				d.Role = "fabric"
			}
		case strings.HasPrefix(class, "0x02"):
			d.Role = "network"
		case d.Driver == "vfio-pci":
			d.Role = "other"
		default:
			continue
		}
		d.Selector = strings.ToUpper(strings.TrimPrefix(read(path+"/vendor"), "0x") + ":" + strings.TrimPrefix(read(path+"/device"), "0x"))
		if v, err := strconv.Atoi(read(path + "/numa_node")); err == nil {
			d.NUMA = v
		}
		if group, err := os.Readlink(path + "/iommu_group"); err == nil {
			d.Group = filepath.Base(group)
			peers, err := os.ReadDir(path + "/iommu_group/devices")
			_, vf := os.Lstat(path + "/physfn")
			_, net := os.Stat(path + "/net")
			vfs, _ := filepath.Glob(path + "/virtfn*")
			if class == "0x020000" && vf == nil && read(path+"/physfn/vendor") == read(path+"/vendor") && read(path+"/physfn/class") == class {
				d.Role = "ethernetVF"
			}
			d.Isolated = !unsafe && err == nil && len(peers) == 1 && peers[0].Name() == e.Name() && (os.IsNotExist(vf) || d.Role == "ethernetVF") && os.IsNotExist(net) && len(vfs) == 0
		}
		inv.Devices = append(inv.Devices, d)
	}
	ports, err := os.ReadDir(sys + "/class/infiniband")
	if err != nil && !os.IsNotExist(err) {
		return inv, err
	}
	for _, port := range ports {
		inv.RDMA = append(inv.RDMA, port.Name())
	}
	inv.ObservedAt = meta.Now()
	return inv, nil
}

// The operator reads only the latest line from the node's DaemonSet pod.
// No listener, host write access or Kubernetes credentials are needed.
func Run() error {
	for {
		inv, err := Scan("/sys")
		if err != nil {
			return err
		}
		if err = json.NewEncoder(os.Stdout).Encode(inv); err != nil {
			return err
		}
		time.Sleep(30 * time.Second)
	}
}
