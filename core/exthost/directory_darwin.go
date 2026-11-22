package exthost

import "golang.org/x/sys/unix"

const searchDirectoryFlags = 0x40000000 | unix.O_DIRECTORY | unix.O_CLOEXEC
