//go:build wasip1

package abi

// The export name is a literal because wasmexport takes no constant; the abi tests check it equals MarkerName(ABIMajor, ABIMinor).
//
//go:wasmexport dm_abi_1_1
func abiMarker() {}
