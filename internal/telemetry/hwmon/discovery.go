package hwmon

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"tokenwatt/internal/model"
)

const maxUSBAncestryDepth = 64

var (
	usbDeviceNamePattern = regexp.MustCompile(`^([0-9]+)-([0-9]+(?:\.[0-9]+)*)$`)
	pciAddressPattern    = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]$`)
)

type discoveredDevice struct {
	device    model.Device
	specs     []channelSpec
	entryName string
}

type identityMethod string

const (
	identityMethodDegraded identityMethod = "degraded"
	identityMethodSerial   identityMethod = "serial"
	identityMethodTopology identityMethod = "usb_topology"
)

type usbIdentity struct {
	vendor       string
	product      string
	serial       string
	productName  string
	manufacturer string
	controller   string
	devpath      string
	reason       string
}

func (c *Collector) scan(ctx context.Context) ([]discoveredDevice, error) {
	entries, err := c.fs.ReadDir(c.config.SysfsRoot)
	if err != nil {
		return nil, fmt.Errorf("read hwmon class directory %q: %w", c.config.SysfsRoot, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	found := make([]discoveredDevice, 0, len(entries))
	var scanErrors []error
	for _, entry := range entries {
		if _, ok := hwmonEntryName(entry.Name()); !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		device, compatible, err := c.discoverOne(ctx, entry.Name())
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			scanErrors = append(scanErrors, fmt.Errorf("discover hwmon %s: %w", entry.Name(), err))
			continue
		}
		if compatible {
			found = append(found, device)
		}
	}
	resolveDuplicateIDs(found)
	sort.Slice(found, func(i, j int) bool { return found[i].device.ID < found[j].device.ID })
	return found, errors.Join(scanErrors...)
}

func (c *Collector) discoverOne(ctx context.Context, entryName string) (discoveredDevice, bool, error) {
	hwmonPath := filepath.Join(c.config.SysfsRoot, entryName)
	driverPath := filepath.Join(hwmonPath, "device", "driver")
	resolvedDriver, err := c.fs.EvalSymlinks(driverPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return discoveredDevice{}, false, nil
		}
		return discoveredDevice{}, false, fmt.Errorf("resolve hwmon driver %q: %w", driverPath, err)
	}
	driverName := filepath.Base(resolvedDriver)
	if !compatibleDriver(driverName) {
		return discoveredDevice{}, false, nil
	}
	resolvedPath, resolutionErr := c.fs.EvalSymlinks(hwmonPath)
	if errors.Is(resolutionErr, os.ErrNotExist) {
		return discoveredDevice{}, false, nil
	}
	if resolutionErr != nil {
		resolvedPath = hwmonPath
	}
	identity, err := c.readUSBIdentity(ctx, resolvedPath, resolutionErr)
	if err != nil {
		return discoveredDevice{}, false, err
	}
	specs, err := readChannelSpecs(c.fs, resolvedPath)
	if err != nil {
		return discoveredDevice{}, false, err
	}
	device := newDiscoveredDevice(entryName, hwmonPath, resolvedPath, driverName, identity, specs)
	return device, true, nil
}

func compatibleDriver(name string) bool {
	return name == "corsairpsu" || name == "corsair-psu"
}

func hwmonEntryName(name string) (int, bool) {
	if !strings.HasPrefix(name, "hwmon") {
		return 0, false
	}
	text := strings.TrimPrefix(name, "hwmon")
	index, err := strconv.Atoi(text)
	if err != nil || index < 0 || strconv.Itoa(index) != text {
		return 0, false
	}
	return index, true
}

func newDiscoveredDevice(entryName, hwmonPath, resolvedPath, driver string, identity usbIdentity, specs []channelSpec) discoveredDevice {
	index, _ := hwmonEntryName(entryName)
	metadata := map[string]any{
		"driver":          driver,
		"hwmon":           entryName,
		"hwmon_index":     index,
		"sysfs_path":      hwmonPath,
		"resolved_path":   resolvedPath,
		"identity_method": string(identityMethodDegraded),
	}
	if identity.vendor != "" {
		metadata["usb_vendor_id"] = identity.vendor
	}
	if identity.product != "" {
		metadata["usb_product_id"] = identity.product
	}
	if identity.controller != "" {
		metadata["usb_controller"] = identity.controller
	}
	if identity.devpath != "" {
		metadata["usb_devpath"] = identity.devpath
	}
	device := model.Device{
		ID:              fallbackDeviceID(entryName),
		SourceID:        SourceID,
		Kind:            "psu",
		Name:            identity.displayName(),
		Serial:          identity.serial,
		Presence:        model.PresencePresent,
		IdentityQuality: identity.quality(),
		IdentityReason:  identity.reason,
		Metadata:        metadata,
	}
	if device.IdentityQuality != model.IdentityDegraded {
		device.Metadata["identity_method"] = string(identity.method())
		device.ID = identity.deviceID()
	}
	found := discoveredDevice{device: device, specs: specs, entryName: entryName}
	found.setID(device.ID)
	return found
}

func (d *discoveredDevice) setID(id string) {
	d.device.ID = id
	d.device.Channels = modelChannels(id, d.specs)
}

func resolveDuplicateIDs(devices []discoveredDevice) {
	counts := make(map[string]int)
	for _, device := range devices {
		if device.device.IdentityQuality == model.IdentityStable || device.device.IdentityQuality == model.IdentityTopology {
			counts[device.device.ID]++
		}
	}
	for i := range devices {
		quality := devices[i].device.IdentityQuality
		if (quality != model.IdentityStable && quality != model.IdentityTopology) || counts[devices[i].device.ID] < 2 {
			continue
		}
		devices[i].device.IdentityQuality = model.IdentityDegraded
		devices[i].device.IdentityReason = "duplicate USB device identity; using a degraded discovery-specific identity"
		devices[i].device.Metadata["identity_method"] = string(identityMethodDegraded)
		devices[i].setID(fallbackDeviceID(devices[i].entryName))
	}
}

func (identity usbIdentity) quality() model.IdentityQuality {
	if validUSBID(identity.vendor) && validUSBID(identity.product) && identity.serial != "" {
		return model.IdentityStable
	}
	if validUSBID(identity.vendor) && validUSBID(identity.product) && identity.controller != "" && identity.devpath != "" {
		return model.IdentityTopology
	}
	return model.IdentityDegraded
}

func (identity usbIdentity) method() identityMethod {
	switch identity.quality() {
	case model.IdentityStable:
		return identityMethodSerial
	case model.IdentityTopology:
		return identityMethodTopology
	default:
		return identityMethodDegraded
	}
}

func (identity usbIdentity) deviceID() string {
	if identity.quality() == model.IdentityStable {
		return stableDeviceID(identity)
	}
	return topologyDeviceID(identity)
}

func stableDeviceID(identity usbIdentity) string {
	parts := []string{
		strings.ToLower(identity.vendor),
		strings.ToLower(identity.product),
		identity.serial,
	}
	for i := range parts {
		parts[i] = url.QueryEscape(parts[i])
	}
	return "hwmon:usb:" + strings.Join(parts, ":")
}

func topologyDeviceID(identity usbIdentity) string {
	return "hwmon:usb:" + strings.ToLower(identity.controller) + ":" + identity.devpath + ":" +
		strings.ToLower(identity.vendor) + ":" + strings.ToLower(identity.product)
}

func fallbackDeviceID(entryName string) string {
	return "hwmon:degraded:" + url.QueryEscape(entryName)
}

func (c *Collector) readUSBIdentity(ctx context.Context, resolvedPath string, resolutionErr error) (usbIdentity, error) {
	if resolutionErr != nil {
		return usbIdentity{reason: "hwmon path could not be resolved; USB identity is unavailable"}, nil
	}
	usbDirectory, devpath, found := findUSBDevice(resolvedPath)
	if !found {
		return usbIdentity{reason: "USB device topology was not found in the resolved hwmon path"}, nil
	}
	if err := ctx.Err(); err != nil {
		return usbIdentity{}, err
	}
	// Read only the USB device directory. In particular, do not walk into a
	// hub or host controller and mistake their attributes for this device's.
	identity := readUSBAttributes(c.fs, usbDirectory)
	identity.devpath = devpath
	identity.controller = findUSBController(usbDirectory)
	identity.readOptionalNames(c.fs, usbDirectory)
	identity.reason = identity.identityReason()
	return identity, nil
}

// findUSBDevice locates the deepest USB device directory in a resolved hwmon
// path. USB interface, HID, and hwmon directories do not match this pattern.
func findUSBDevice(path string) (directory, devpath string, found bool) {
	for current, depth := path, 0; ; {
		matches := usbDeviceNamePattern.FindStringSubmatch(filepath.Base(current))
		if matches != nil {
			return current, matches[2], true
		}
		parent := filepath.Dir(current)
		if parent == current || current == "." || depth >= maxUSBAncestryDepth {
			break
		}
		current, depth = parent, depth+1
	}
	return "", "", false
}

// findUSBController returns the nearest PCI ancestor of a USB device. The
// controller is host topology, not a device serial or a USB bus number.
func findUSBController(usbDirectory string) string {
	for current := filepath.Dir(usbDirectory); ; current = filepath.Dir(current) {
		name := filepath.Base(current)
		if pciAddressPattern.MatchString(name) {
			return strings.ToLower(name)
		}
		parent := filepath.Dir(current)
		if parent == current || current == "." {
			break
		}
	}
	return ""
}

func readUSBAttributes(fs FS, directory string) usbIdentity {
	vendor, vendorErr := readOptionalText(fs, filepath.Join(directory, "idVendor"))
	product, productErr := readOptionalText(fs, filepath.Join(directory, "idProduct"))
	serial, serialErr := readOptionalText(fs, filepath.Join(directory, "serial"))
	identity := usbIdentity{}
	if vendorErr == nil {
		identity.vendor = vendor
	}
	if productErr == nil {
		identity.product = product
	}
	if serialErr == nil {
		identity.serial = serial
	}
	return identity
}

func readOptionalText(fs FS, path string) (string, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func (identity *usbIdentity) readOptionalNames(fs FS, directory string) {
	identity.productName, _ = readOptionalText(fs, filepath.Join(directory, "product"))
	identity.manufacturer, _ = readOptionalText(fs, filepath.Join(directory, "manufacturer"))
}

func validUSBID(value string) bool {
	if len(value) != 4 {
		return false
	}
	for _, digit := range value {
		if !strings.ContainsRune("0123456789abcdefABCDEF", digit) {
			return false
		}
	}
	return true
}

func (identity usbIdentity) identityReason() string {
	switch identity.quality() {
	case model.IdentityStable:
		return ""
	case model.IdentityTopology:
		return "USB device serial is unavailable; using host-local PCI/USB topology identity"
	default:
		return incompleteIdentityReason(identity)
	}
}

func incompleteIdentityReason(identity usbIdentity) string {
	missing := make([]string, 0, 5)
	if !validUSBID(identity.vendor) {
		missing = append(missing, "idVendor")
	}
	if !validUSBID(identity.product) {
		missing = append(missing, "idProduct")
	}
	if identity.serial == "" {
		missing = append(missing, "serial")
	}
	if identity.controller == "" {
		missing = append(missing, "USB PCI controller")
	}
	if identity.devpath == "" {
		missing = append(missing, "USB device topology")
	}
	return "USB device identity is incomplete or invalid: " + strings.Join(missing, ", ")
}

func (identity usbIdentity) displayName() string {
	name := strings.TrimSpace(identity.manufacturer + " " + identity.productName)
	if name == "" {
		return "Corsair PSU"
	}
	return name
}
