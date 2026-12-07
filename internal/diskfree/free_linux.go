package diskfree

import "syscall"

func blockSize(st *syscall.Statfs_t) int64 { return firstSet(st.Frsize, st.Bsize) }

func firstSet[T int32 | int64](a, b T) int64 {
	if a > 0 {
		return int64(a)
	}
	return int64(b)
}
