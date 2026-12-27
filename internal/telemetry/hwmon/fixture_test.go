package hwmon

import (
	"fmt"
	"os"
	"path/filepath"
)

const testSysfsRoot = "/sys/class/hwmon"

type deviceFixture struct {
	index    int
	resolved string
	usb      string
	driver   string
	vendor   string
	product  string
	serial   string
	channels map[string]string
}

func newDeviceFixture(index int, serial string) deviceFixture {
	resolved := fmt.Sprintf("/sys/devices/pci0000:00/usb1/1-%d/1-%d:1.0/0003:1B1F:0028.0001/hwmon/hwmon%d", index, index, index)
	return deviceFixture{
		index:    index,
		resolved: resolved,
		usb:      fmt.Sprintf("/sys/devices/pci0000:00/usb1/1-%d", index),
		driver:   "corsairpsu",
		vendor:   "1b1f",
		product:  "0028",
		serial:   serial,
		channels: map[string]string{
			"power1_input": "1000000",
			"in0_input":    "230000",
			"temp1_input":  "40000",
			"fan1_input":   "1000",
		},
	}
}

func (d deviceFixture) classPath() string {
	return filepath.Join(testSysfsRoot, fmt.Sprintf("hwmon%d", d.index))
}

func (d deviceFixture) install(fs *fakeFS) {
	fs.addDirEntry(testSysfsRoot, filepath.Base(d.classPath()))
	fs.setLink(d.classPath(), d.resolved)
	fs.setLink(filepath.Join(d.classPath(), "device", "driver"), filepath.Join("/sys/bus/hid/drivers", d.driver))
	entries := make([]fakeEntry, 0, len(d.channels)+6)
	for name := range d.channels {
		entries = append(entries, fakeEntry{name: name})
		fs.setFile(filepath.Join(d.resolved, name), d.channels[name])
	}
	for _, name := range []string{"power1_label", "power5_input", "in4_input", "curr5_input", "temp3_input", "fan2_input"} {
		entries = append(entries, fakeEntry{name: name})
	}
	fs.setDir(d.resolved, dirEntries(entries)...)
	if d.vendor != "" {
		fs.setFile(filepath.Join(d.usb, "idVendor"), d.vendor)
	}
	if d.product != "" {
		fs.setFile(filepath.Join(d.usb, "idProduct"), d.product)
	}
	if d.serial != "" {
		fs.setFile(filepath.Join(d.usb, "serial"), d.serial)
	}
	fs.setFile(filepath.Join(d.usb, "manufacturer"), "Corsair")
	fs.setFile(filepath.Join(d.usb, "product"), "HX Test")
}

func dirEntries(entries []fakeEntry) []os.DirEntry {
	result := make([]os.DirEntry, len(entries))
	for i := range entries {
		result[i] = entries[i]
	}
	return result
}
