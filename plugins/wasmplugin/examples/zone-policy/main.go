//go:build tinygo && wasm_unknown

// A third-party module, compiled independently of the service.
// TinyGo -target=wasm-unknown (no WASI, syscalls, imports or network).
package main

import (
	"bytes"
	"unsafe"
)

var input [40 << 10]byte
var blue = []byte(`{"nameservers":["blue1.example.net","blue2.example.net"]}`)
var green = []byte(`{"nameservers":["green1.example.net","green2.example.net"]}`)

//go:wasmexport alloc
func alloc(n uint32) uint32 {
	if n == 0 || n > uint32(len(input)) {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(&input[0])))
}

//go:wasmexport invoke
func invoke(ptr, n uint32) uint64 {
	if n == 0 || n > uint32(len(input)) || ptr != uint32(uintptr(unsafe.Pointer(&input[0]))) {
		return 0
	}
	// This plugin's strict schema admits precisely one key, pool, with two
	// enumerated values. The host serializes validated JSON in compact form;
	// the other input is a validated ASCII hostname (no quote characters).
	result := blue
	if bytes.Contains(input[:n], []byte(`"pool":"green"`)) {
		result = green
	}
	return uint64(uint32(uintptr(unsafe.Pointer(&result[0]))))<<32 | uint64(len(result))
}

func main() {}
