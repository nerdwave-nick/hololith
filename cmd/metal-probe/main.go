//go:build darwin

// Command metal-probe checks whether this macOS machine (a CI runner) exposes a usable Metal
// device: it compiles a compute and a render shader from source at runtime, runs
// compute-then-draw into a 64x64 texture, reads it back and checks every pixel. It prints one JSON
// line and exits non-zero on failure. See the lit ticket "Probe Metal availability on GitHub
// Actions macOS runners" (project feat/hololith).
package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Metal -framework Foundation
int hololith_metal_probe(char *out, int outlen);
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

func main() {
	buf := make([]byte, 8192)
	rc := C.hololith_metal_probe((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	fmt.Println(C.GoString((*C.char)(unsafe.Pointer(&buf[0]))))
	if rc != 0 {
		os.Exit(1)
	}
}
