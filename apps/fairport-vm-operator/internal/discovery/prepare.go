package discovery

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
)

type Device struct{ Address, Selector, Role, Group, Driver string }

// Only whole, isolated accelerator groups are candidates. Never bind by vendor ID.
func Candidates(inv api.Inventory) ([]Device, error) {
	out := []Device{}
	groups := map[string]bool{}
	addresses := map[string]bool{}
	for _, d := range inv.Devices {
		if d.Role != "gpu" && d.Role != "fabric" {
			if d.Driver == "vfio-pci" && !(d.Role == "ethernetVF" && d.Isolated && d.Group != "") {
				return nil, fmt.Errorf("unidentified VFIO device")
			}
			continue
		}
		// The scanner identifies a management bridge by VPD and rejects any netdev.
		supported := d.Driver == "" || d.Driver == "vfio-pci" || d.Role == "gpu" && d.Driver == "nvidia" || d.Role == "fabric" && d.Driver == "mlx5_core"
		if !supported || addresses[d.Address] || !d.Isolated || d.Group == "" || groups[d.Group] || !bdf.MatchString(d.Address) {
			return nil, fmt.Errorf("unsafe device %s", d.Address)
		}
		groups[d.Group] = true
		addresses[d.Address] = true
		out = append(out, Device{d.Address, d.Selector, d.Role, d.Group, d.Driver})
	}
	return out, nil
}

var bdf = regexp.MustCompile("^[a-f0-9]{4}:[a-f0-9]{2}:[a-f0-9]{2}[.][0-7]$")

//go:embed release.py
var releaseStorage string

// Run only in the one-shot preparation Job on a drained Ubuntu worker.
func Prepare() error {
	var want []Device
	if err := json.Unmarshal([]byte(os.Getenv("DEVICES")), &want); err != nil {
		return err
	}
	if read("/proc/sys/kernel/random/boot_id") != os.Getenv("BOOT_ID") || os.Getenv("BOOT_ID") == "" {
		return fmt.Errorf("boot identity changed")
	}
	host := func(script string) error {
		c := exec.Command("chroot", "/host", "/bin/bash", "-euc", script)
		c.Stdin = strings.NewReader(os.Getenv("APPARMOR_PROFILE"))
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	}
	if err := host(`
 test -c /dev/kvm
 test "$(wc -l </proc/swaps)" -eq 1
 if test -z "${RELEASE_DATA:-}"; then vgs fp_vm >/dev/null; fi
 modprobe dm_crypt
 command -v pgrep >/dev/null
 if pgrep -f '^(/[^ ]*/)?qemu-(system-|kvm)' >/dev/null; then exit 1; fi
 `); err != nil {
		return err
	}
	if len(want) > 0 {
		// The host starts monitoring again at boot, even on a cordoned worker.
		stop := exec.Command("chroot", "/host", "nsenter", "--target", "1", "--mount", "--root", "--wd",
			"--", "bash", "-euc", stopGPUServices)
		stop.Stdout, stop.Stderr = os.Stdout, os.Stderr
		if err := stop.Run(); err != nil {
			return fmt.Errorf("stop GPU services: %w", err)
		}
		if err := host(`
  modprobe vfio-pci
  command -v fuser >/dev/null
  for attempt in {1..60}; do
    busy=
    for dev in /dev/nvidia* /dev/dri/* /dev/vfio/* /dev/infiniband/*; do
      if test -c "$dev" && fuser "$dev"; then busy=$dev; break; fi
    done
    if test -z "$busy"; then exit 0; fi
    sleep 2
  done
  echo "busy device $busy" >&2
  exit 1
  `); err != nil {
			return err
		}
	}
	inv, err := Scan("/sys")
	if err != nil {
		return err
	}
	got, err := Candidates(inv)
	if err != nil || !slices.Equal(want, got) {
		return fmt.Errorf("PCI topology or driver changed")
	}
	if err := host(loadProfile); err != nil {
		return err
	}
	// Return only the local disk group. The manager checks it before use.
	gid, err := exec.Command("chroot", "/host", "getent", "group", "disk").Output()
	if err != nil {
		return err
	}
	fields := strings.Split(string(gid), ":")
	if len(fields) != 4 || fields[0] != "disk" || fields[2] == "0" {
		return fmt.Errorf("invalid disk group")
	}
	if release := os.Getenv("RELEASE_DATA"); release != "" {
		// Host udev signals LVM through System V IPC in the host namespace.
		cmd := exec.Command("chroot", "/host", "nsenter", "--target", "1", "--mount", "--ipc", "--root", "--wd",
			"--", "python3", "-I", "-c", releaseStorage, release)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("burn-in storage release: %w", err)
		}
	}
	if err := bind("/sys", got); err != nil {
		return err
	}
	return os.WriteFile("/dev/termination-log", []byte(fields[2]), 0600)
}

const stopGPUServices = `
 if compgen -G '/sys/bus/pci/drivers/nvidia/????:??:??.?' >/dev/null; then
   processes=$(nvidia-smi --query-compute-apps=pid --format=csv,noheader)
   if test -n "$processes"; then echo 'GPU compute still active' >&2; exit 1; fi
 fi
 for service in nvidia-dcgm nvidia-fabricmanager nvidia-persistenced; do
   state=$(systemctl show -p ActiveState --value "$service")
   case "$state" in
     inactive|failed) continue ;;
   esac
   systemctl stop "$service"
 done
`

const loadProfile = `
 tmp=$(mktemp)
 trap 'rm -f "$tmp"' EXIT
 cat > "$tmp"
 test -s "$tmp"
 dest=/etc/apparmor.d/fp-virt
 apparmor_parser -Q -T "$tmp"
 if test -e "$dest"; then cmp "$tmp" "$dest"; else install -m 0644 "$tmp" "$dest"; fi
 apparmor_parser -r "$dest"
 grep -Fxq 'fp-virt (enforce)' /sys/kernel/security/apparmor/profiles
`

func bind(sys string, devices []Device) error {
	for _, d := range devices {
		path := sys + "/bus/pci/devices/" + d.Address
		override := read(path + "/driver_override")
		if read(path+"/boot_vga") == "1" || (override != "" && override != "(null)" && override != "vfio-pci") {
			return fmt.Errorf("protected device %s", d.Address)
		}
	}
	for _, d := range devices {
		if d.Driver == "vfio-pci" {
			continue
		}
		path := sys + "/bus/pci/devices/" + d.Address
		if err := os.WriteFile(path+"/driver_override", []byte("vfio-pci\n"), 0); err != nil {
			return err
		}
		if d.Driver != "" {
			if err := os.WriteFile(path+"/driver/unbind", []byte(d.Address), 0); err != nil {
				return err
			}
		}
		if err := os.WriteFile(sys+"/bus/pci/drivers/vfio-pci/bind", []byte(d.Address), 0); err != nil {
			return err
		}
	}
	return nil
}
