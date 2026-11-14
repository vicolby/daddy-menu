package output

import "unsafe"

type iovec struct{ ptr, n uint32 }

var buffer [1 << 20]byte
var vectors [4096]iovec

//go:wasmimport wasi_snapshot_preview1 fd_write
func fdWrite(fd uint32, vectors unsafe.Pointer, n uint32, written unsafe.Pointer) uint32

//go:wasmimport dm_view log
func log(ptr, n uint32)

func Burst(fd uint32) {
	for i := range vectors {
		vectors[i] = iovec{uint32(uintptr(unsafe.Pointer(&buffer[0]))), uint32(len(buffer))}
	}
	started := []byte("started")
	log(uint32(uintptr(unsafe.Pointer(&started[0]))), uint32(len(started)))
	var written uint32
	fdWrite(fd, unsafe.Pointer(&vectors[0]), uint32(len(vectors)), unsafe.Pointer(&written))
}
