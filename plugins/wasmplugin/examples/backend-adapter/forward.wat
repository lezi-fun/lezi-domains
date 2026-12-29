(module
  (import "lezi_host_v2" "call" (func $forward (param i32 i32 i32 i32) (result i32)))
  (memory (export "memory") 2 2)
  (data (i32.const 64) "{\"method\":\"upstream.forward\",\"params\":{}}")
  (data (i32.const 256) "{\"ok\":true}")
  (func (export "alloc") (param i32) (result i32) i32.const 2048)
  (func (export "invoke") (param i32 i32) (result i64)
    i32.const 64 i32.const 41 i32.const 512 i32.const 128 call $forward drop
    ;; Host independently refuses failed or missing broker calls.
    i64.const 1099511627787))
