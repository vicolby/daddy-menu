package watcher

/*
#cgo LDFLAGS: -framework CoreServices
#include <stdlib.h>
#include "fsevents_darwin.h"
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

// FSEvents flag bits, from CoreServices/FSEvents.h.
const (
	flagMustScanSubDirs = 0x00000001
	flagUserDropped     = 0x00000002
	flagKernelDropped   = 0x00000004
	flagRootChanged     = 0x00000020
	flagItemIsFile      = 0x00010000
)

// fsLatency is how long FSEvents coalesces events inside the kernel before it calls back.
const fsLatency = 0.05

var (
	streamsMu sync.Mutex
	streams   = map[uintptr]*fsSource{}
	nextID    uintptr
)

type fsSource struct {
	id     uintptr
	stream *C.dm_stream
	out    chan []rawEvent
	done   chan struct{}
	once   sync.Once
}

// newSource starts an FSEvents stream on the tree at root.
func newSource(root string) (source, error) {
	s := &fsSource{out: make(chan []rawEvent, 64), done: make(chan struct{})}
	streamsMu.Lock()
	nextID++
	s.id = nextID
	streams[s.id] = s
	streamsMu.Unlock()
	path := C.CString(root)
	defer C.free(unsafe.Pointer(path))
	s.stream = C.dm_stream_start(path, C.uintptr_t(s.id), fsLatency)
	if s.stream == nil {
		streamsMu.Lock()
		delete(streams, s.id)
		streamsMu.Unlock()
		return nil, errors.New("watcher: FSEvents could not watch " + root)
	}
	return s, nil
}

func (s *fsSource) events() <-chan []rawEvent { return s.out }

func (s *fsSource) close() {
	s.once.Do(func() {
		// Releasing the callback first means one blocked on a full channel returns, so stopping the stream cannot wait on it.
		close(s.done)
		C.dm_stream_stop(s.stream)
		streamsMu.Lock()
		delete(streams, s.id)
		streamsMu.Unlock()
	})
}

//export dmFSEventsCallback
func dmFSEventsCallback(id C.uintptr_t, n C.size_t, paths **C.char, flags *C.uint32_t) {
	streamsMu.Lock()
	s := streams[uintptr(id)]
	streamsMu.Unlock()
	if s == nil {
		return
	}
	cPaths := unsafe.Slice(paths, int(n))
	cFlags := unsafe.Slice(flags, int(n))
	batch := make([]rawEvent, len(cPaths))
	for i := range batch {
		f := uint32(cFlags[i])
		batch[i] = rawEvent{
			path:   C.GoString(cPaths[i]),
			isFile: f&flagItemIsFile != 0,
			rescan: f&(flagMustScanSubDirs|flagUserDropped|flagKernelDropped|flagRootChanged) != 0,
		}
	}
	select {
	case s.out <- batch:
	case <-s.done:
	}
}
