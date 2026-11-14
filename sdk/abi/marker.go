package abi

import (
	"strconv"
	"strings"
)

// A module records the ABI version it was built against as an exported function named MarkerName,
// which the core reads from the module's export list before it instantiates the module.
// marker_wasip1.go exports the marker for ABIMajor and ABIMinor from every module that imports this package.

// MarkerPrefix starts the name of the marker export.
const MarkerPrefix = "dm_abi_"

// MarkerName is the marker export of a module built against ABI major.minor.
func MarkerName(major, minor uint16) string {
	return MarkerPrefix + strconv.Itoa(int(major)) + "_" + strconv.Itoa(int(minor))
}

// ParseMarker reports the ABI version a marker export name records.
func ParseMarker(name string) (major, minor uint16, ok bool) {
	rest, found := strings.CutPrefix(name, MarkerPrefix)
	if !found {
		return 0, 0, false
	}
	maj, min, found := strings.Cut(rest, "_")
	if !found {
		return 0, 0, false
	}
	ma, err := strconv.ParseUint(maj, 10, 16)
	if err != nil {
		return 0, 0, false
	}
	mi, err := strconv.ParseUint(min, 10, 16)
	if err != nil {
		return 0, 0, false
	}
	// Only the canonical spelling is a marker, so one version has one name.
	if MarkerName(uint16(ma), uint16(mi)) != name {
		return 0, 0, false
	}
	return uint16(ma), uint16(mi), true
}
