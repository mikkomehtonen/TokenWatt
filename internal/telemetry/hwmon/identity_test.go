package hwmon

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"tokenwatt/internal/model"
)

func newHierarchyFixture(index int, bus, devpath, serial string) deviceFixture {
	fixture := newDeviceFixture(index, serial)
	fixture.driver = "corsair-psu"
	fixture.vendor = "1b1c"
	fixture.product = "1c1f"
	setHierarchyPath(&fixture, bus, devpath, "0002")
	return fixture
}

func setHierarchyPath(fixture *deviceFixture, bus, devpath, hidInstance string) {
	deviceName := bus + "-" + devpath
	usb := fmt.Sprintf("/sys/devices/pci0000:00/0000:00:14.0/usb%s", bus)
	if separator := strings.LastIndex(devpath, "."); separator >= 0 {
		usb += "/" + bus + "-" + devpath[:separator]
	}
	usb += "/" + deviceName
	fixture.usb = usb
	fixture.resolved = filepath.Join(
		usb,
		deviceName+":1.0",
		"0003:1B1C:1C1F."+hidInstance,
		"hwmon",
		fmt.Sprintf("hwmon%d", fixture.index),
	)
}

func setAncestorUSBAttributes(fs *fakeFS, directory, vendor, product, serial string) {
	fs.setFile(filepath.Join(directory, "idVendor"), vendor)
	fs.setFile(filepath.Join(directory, "idProduct"), product)
	fs.setFile(filepath.Join(directory, "serial"), serial)
}

func TestSerialIdentityTakesPriorityOverTopology(t *testing.T) {
	fs := newFakeFS()
	fixture := newHierarchyFixture(6, "1", "12.2", "PSU-SERIAL")
	fixture.install(fs)
	setAncestorUSBAttributes(fs, filepath.Dir(fixture.usb), "aaaa", "bbbb", "ANCESTOR-SERIAL")

	devices := mustDiscover(t, newTestCollector(fs))
	requireDeviceCount(t, devices, 1)
	if devices[0].ID != "hwmon:usb:1b1c:1c1f:PSU-SERIAL" {
		t.Fatalf("serial identity = %q", devices[0].ID)
	}
	if devices[0].IdentityQuality != model.IdentityStable || devices[0].Metadata["identity_method"] != "serial" {
		t.Fatalf("serial identity quality = %+v", devices[0])
	}
	if devices[0].Serial != "PSU-SERIAL" {
		t.Fatalf("serial attribute = %q", devices[0].Serial)
	}
}

func TestTopologyIdentityUsesPSUDeviceAndIgnoresAncestors(t *testing.T) {
	fs := newFakeFS()
	fixture := newHierarchyFixture(6, "1", "12.2", "")
	fixture.install(fs)
	// These attributes must not leak from the hub or USB host controller.
	setAncestorUSBAttributes(fs, filepath.Dir(fixture.usb), "aaaa", "bbbb", "HUB-SERIAL")
	setAncestorUSBAttributes(fs, "/sys/devices/pci0000:00/0000:00:14.0", "cccc", "dddd", "HOST-SERIAL")

	devices := mustDiscover(t, newTestCollector(fs))
	requireDeviceCount(t, devices, 1)
	device := devices[0]
	if device.ID != "hwmon:usb:0000:00:14.0:12.2:1b1c:1c1f" {
		t.Fatalf("topology identity = %q", device.ID)
	}
	if device.IdentityQuality != model.IdentityTopology || device.Metadata["identity_method"] != "usb_topology" {
		t.Fatalf("topology identity quality = %+v", device)
	}
	if device.Serial != "" || strings.Contains(device.ID, "HUB-SERIAL") || strings.Contains(device.ID, "HOST-SERIAL") {
		t.Fatalf("ancestor identity leaked into device: %+v", device)
	}
	if !strings.Contains(device.IdentityReason, "host-local") {
		t.Fatalf("topology identity does not explain its scope: %+v", device)
	}
	if device.Metadata["usb_devpath"] != "12.2" || device.Metadata["usb_controller"] != "0000:00:14.0" {
		t.Fatalf("topology metadata = %+v", device.Metadata)
	}
}

func TestTopologyIdentityHandlesIdenticalDevicesOnDifferentPorts(t *testing.T) {
	fs := newFakeFS()
	first := newHierarchyFixture(6, "1", "12.2", "")
	second := newHierarchyFixture(7, "1", "12.3", "")
	first.install(fs)
	second.install(fs)

	devices := mustDiscover(t, newTestCollector(fs))
	requireDeviceCount(t, devices, 2)
	wantIDs := map[string]bool{
		"hwmon:usb:0000:00:14.0:12.2:1b1c:1c1f": true,
		"hwmon:usb:0000:00:14.0:12.3:1b1c:1c1f": true,
	}
	for _, device := range devices {
		if !wantIDs[device.ID] {
			t.Errorf("unexpected topology identity %q", device.ID)
		}
		if device.IdentityQuality != model.IdentityTopology {
			t.Errorf("device identity quality = %s", device.IdentityQuality)
		}
	}
}

func TestTopologyIdentityIgnoresHwmonAndUSBEnumerationChanges(t *testing.T) {
	fs := newFakeFS()
	fixture := newHierarchyFixture(6, "1", "12.2", "")
	fixture.install(fs)
	fs.setFile(filepath.Join(fixture.usb, "devnum"), "7")
	collector := newTestCollector(fs)
	first := mustDiscover(t, collector)
	requireDeviceCount(t, first, 1)
	identity := first[0].ID
	requireEpoch(t, mustPoll(t, collector), 1)

	// A new hwmon index, HID instance, and USB devnum are not identity inputs.
	fs.removeLink(fixture.classPath())
	fixture.index = 11
	setHierarchyPath(&fixture, "1", "12.2", "0009")
	fixture.install(fs)
	fs.setFile(filepath.Join(fixture.usb, "devnum"), "8")
	second := mustDiscover(t, collector)
	requireSameDeviceID(t, second, identity)
	if second[0].Metadata["hwmon_index"] != 11 {
		t.Fatalf("hwmon index was not updated: %+v", second[0].Metadata)
	}
	requireEpoch(t, mustPoll(t, collector), 1)

	// Renumbering the USB bus also leaves the persistent topology ID unchanged.
	fs.removeLink(fixture.classPath())
	fixture.index = 12
	setHierarchyPath(&fixture, "2", "12.2", "000a")
	fixture.install(fs)
	fs.setFile(filepath.Join(fixture.usb, "devnum"), "9")
	third := mustDiscover(t, collector)
	requireSameDeviceID(t, third, identity)
	if third[0].IdentityQuality != model.IdentityTopology {
		t.Fatalf("topology quality changed after enumeration: %+v", third[0])
	}
}

func TestMissingUSBAttributesDoNotUseAncestorIdentity(t *testing.T) {
	tests := []struct {
		name    string
		vendor  string
		product string
	}{
		{name: "missing vendor", vendor: "", product: "1c1f"},
		{name: "missing product", vendor: "1b1c", product: ""},
		{name: "missing vendor and product", vendor: "", product: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fs := newFakeFS()
			fixture := newHierarchyFixture(6, "1", "12.2", "")
			fixture.vendor = test.vendor
			fixture.product = test.product
			fixture.install(fs)
			setAncestorUSBAttributes(fs, filepath.Dir(fixture.usb), "aaaa", "bbbb", "HUB-SERIAL")
			setAncestorUSBAttributes(fs, "/sys/devices/pci0000:00/0000:00:14.0", "cccc", "dddd", "HOST-SERIAL")

			devices := mustDiscover(t, newTestCollector(fs))
			requireDeviceCount(t, devices, 1)
			if devices[0].ID != "hwmon:degraded:hwmon6" || devices[0].IdentityQuality != model.IdentityDegraded {
				t.Fatalf("missing attributes produced identity %+v", devices[0])
			}
			if devices[0].Serial != "" || devices[0].Metadata["identity_method"] != "degraded" {
				t.Fatalf("ancestor attributes were used: %+v", devices[0])
			}
		})
	}
}
