//go:build tinygo && wasm_unknown

// A separately compiled hosted package: no WASI, SDK dependency, network or
// Go source in the server. Private storage is scoped by the host, never by IDs
// chosen here. Only an explicitly selected domain is ever read.
package main

import (
	"bytes"
	"unsafe"
)

//go:wasmimport lezi_host_v2 call
func hostCall(requestPtr, requestLen, responsePtr, responseCap uint32) int32

var in [40 << 10]byte
var reply [4096]byte
var get = []byte(`{"method":"storage.get","params":{"key":"visited"}}`)
var set = []byte(`{"method":"storage.set","params":{"key":"visited","value":"yes"}}`)
var domain = []byte(`{"method":"domain.read","params":{}}`)
var first = []byte(`{"message":"First check completed. A private marker was saved."}`)
var again = []byte(`{"message":"Check completed. Your previous private marker was found."}`)
var bound = []byte(`{"message":"Selected domain verified; private workspace marker updated."}`)

func ptr(s []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&s[0]))) }
func host(req []byte) int32 {
	return hostCall(ptr(req), uint32(len(req)), ptr(reply[:]), uint32(len(reply)))
}

//go:wasmexport alloc
func alloc(n uint32) uint32 {
	if n == 0 || n > uint32(len(in)) {
		return 0
	}
	return ptr(in[:])
}

//go:wasmexport invoke
func invoke(p, n uint32) uint64 {
	if p != ptr(in[:]) || n == 0 || n > uint32(len(in)) {
		return 0
	}
	got := host(get)
	if got < 1 || got > int32(len(reply)) {
		return 0
	}
	result := first
	if bytes.Contains(reply[:got], []byte(`"found":true`)) {
		result = again
	}
	// Strict empty configuration means this tag can only occur in host input;
	// do not guess domain identity or pass a freely chosen ID to the broker.
	if bytes.Contains(in[:n], []byte(`"input":{"domain":"`)) {
		if host(domain) < 1 {
			return 0
		}
		result = bound
	}
	if host(set) < 1 {
		return 0
	}
	return uint64(ptr(result))<<32 | uint64(len(result))
}
func main() {}
