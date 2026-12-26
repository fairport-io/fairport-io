package discovery

import (
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBindGuardrails(t *testing.T) {
	gpu := api.HostDevice{Role: "gpu", Group: "11", Address: "0000:01:00.0", Isolated: true, Driver: "nvidia"}
	nic := api.HostDevice{Role: "network", Group: "12", Address: "0000:02:00.0", Driver: "mlx5_core"}
	for _, change := range []func(*api.HostDevice){
		func(d *api.HostDevice) { d.Group = "" },
		func(d *api.HostDevice) { d.Isolated = false },
		func(d *api.HostDevice) { d.Address = "../unsafe" },
		func(d *api.HostDevice) { d.Driver = "unknown" },
		func(d *api.HostDevice) { d.Role = "network"; d.Driver = "vfio-pci" },
	} {
		d := gpu
		change(&d)
		if _, err := Candidates(api.Inventory{Devices: []api.HostDevice{d}}); err == nil {
			t.Fatal("accepted", d)
		}
	}
	fabric := api.HostDevice{Role: "fabric", Driver: "mlx5_core", Group: "13", Address: "0000:03:00.0", Isolated: true}
	devices, err := Candidates(api.Inventory{Devices: []api.HostDevice{gpu, nic, fabric}})
	if err != nil || len(devices) != 2 || devices[1].Address != fabric.Address {
		t.Fatal(devices, err)
	}
	sys := t.TempDir()
	root := sys + "/bus/pci/"
	first := root + "devices/" + gpu.Address
	second := root + "devices/" + fabric.Address
	for _, path := range []string{first + "/driver", second + "/driver", root + "drivers/vfio-pci"} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, flag := range []string{"boot_vga", "driver_override"} {
		path := second + "/" + flag
		if err := os.WriteFile(path, []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		if bind(sys, devices) == nil || read(first+"/driver_override") != "" {
			t.Fatal("partial bind on unsafe set")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := bind(sys, devices); err != nil {
		t.Fatal(err)
	}
	if read(first+"/driver_override") != "vfio-pci" || read(first+"/driver/unbind") != gpu.Address || read(root+"drivers/vfio-pci/bind") != fabric.Address {
		t.Fatal("incorrect bind sequence")
	}
}

func TestLoadProfile(t *testing.T) {
	root := t.TempDir()
	script := strings.NewReplacer("/etc/apparmor.d", root, "/sys/kernel/security/apparmor", root).Replace(loadProfile)
	if strings.Contains(script, "/etc/") || strings.Contains(script, "/sys/") {
		t.Fatal("fixture escaped")
	}
	if err := os.WriteFile(root+"/apparmor_parser", []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	run := func(data string, ok bool) {
		t.Helper()
		cmd := exec.Command("bash", "-euc", script)
		cmd.Stdin = strings.NewReader(data)
		if b, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Fatal(err, string(b))
		}
	}
	if err := os.WriteFile(root+"/profiles", []byte("fp-virt (enforce)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("approved", true)
	run("approved", true)
	run("different", false)
	if read(root+"/fp-virt") != "approved" {
		t.Fatal("overwrote conflicting profile")
	}
	if err := os.WriteFile(root+"/profiles", []byte("fp-virt (complain)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("approved", false)
}

func TestStopGPUServices(t *testing.T) {
	script := `
compgen() { return 0; }
nvidia-smi() { echo "$pids"; }
systemctl() {
    case "$1" in
        show) case "$5" in
            nvidia-fabricmanager) echo activating ;;
            nvidia-persistenced) echo inactive ;;
            *) echo active ;;
        esac ;;
        stop) echo "$2" ;;
        *) exit 1 ;;
    esac
}
` + stopGPUServices
	for _, pids := range []string{"", "14"} {
		cmd := exec.Command("bash", "-euc", script)
		cmd.Env = []string{"pids=" + pids}
		out, err := cmd.Output()
		if pids == "" && (err != nil || string(out) != "nvidia-dcgm\nnvidia-fabricmanager\n") {
			t.Fatalf("unexpected host services %q, %v", out, err)
		}
		if pids != "" && (err == nil || len(out) > 0) {
			t.Fatal("stopped host services with active compute")
		}
	}
}
