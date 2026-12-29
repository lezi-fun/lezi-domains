//go:build tinygo && wasm_unknown

// The host injects the token after checking grants and the destination.
// This plugin has no secrets.get, storage, or HTTP write permission.
package main

import (
	"bytes"
	"unsafe"
)

//go:wasmimport lezi_host_v2 call
func hostCall(requestPtr, requestLen, responsePtr, responseCap uint32) int32

var input [1024]byte
var reply [24 << 10]byte
var request = []byte(`{"method":"http.get","params":{"url":"https://api.cloudflare.com/client/v4/user/tokens/verify","headers":{"Authorization":{"secret":"api_token"}}}}`)
var active = []byte(`{"message":"Cloudflare 已确认令牌有效。"}`)
var inactive = []byte(`{"message":"Cloudflare 未确认令牌有效，请检查令牌及其使用限制。"}`)
var unavailable = []byte(`{"message":"暂时无法验证令牌，请稍后再试。"}`)

func ptr(s []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&s[0]))) }

//go:wasmexport alloc
func alloc(n uint32) uint32 {
	if n == 0 || n > uint32(len(input)) {
		return 0
	}
	return ptr(input[:])
}

// The ABI supplies validated, compact JSON. Match only an immediate
// member of this object, skipping nested values and quoted strings.
// Unknown or escaped field spellings do not count as positive evidence.
func member(obj []byte, key string) []byte {
	if len(obj) == 0 || obj[0] != '{' {
		return nil
	}
	depth := 1
	for i := 1; i < len(obj); i++ {
		switch obj[i] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return nil
			}
		case '"':
			start := i + 1
			for i++; i < len(obj) && obj[i] != '"'; i++ {
				if obj[i] == '\\' {
					i++
				}
			}
			if depth == 1 && i+1 < len(obj) && obj[i+1] == ':' && string(obj[start:i]) == key {
				return obj[i+2:]
			}
		}
	}
	return nil
}

//go:wasmexport invoke
func invoke(p, n uint32) uint64 {
	if p != ptr(input[:]) || n == 0 || n > uint32(len(input)) {
		return 0
	}
	count := hostCall(ptr(request), uint32(len(request)), ptr(reply[:]), uint32(len(reply)))
	if count < 1 || count > int32(len(reply)) {
		return 0
	}
	envelope := reply[:count]
	status := member(envelope, "status")
	message := unavailable
	// The host always encodes an integer HTTP status.
	if len(status) >= 3 {
		switch string(status[:3]) {
		case "200":
			body := member(envelope, "body")
			result := member(body, "result")
			if bytes.HasPrefix(member(body, "success"), []byte("true")) &&
				bytes.HasPrefix(member(result, "status"), []byte(`"active"`)) {
				message = active
			} else {
				message = inactive
			}
		case "400", "401", "403":
			message = inactive
		}
	}
	return uint64(ptr(message))<<32 | uint64(len(message))
}

func main() {}
