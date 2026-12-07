package diskfree

import (
	"syscall"
	"testing"
)

func TestBlocksAreCountedInTheFragmentSizeNotTheTransferSize(t *testing.T) {
	if got := blockSize(&syscall.Statfs_t{Bsize: 1 << 20, Frsize: 4096}); got != 4096 {
		t.Fatalf("block size = %d, want the fragment size 4096", got)
	}
	if got := blockSize(&syscall.Statfs_t{Bsize: 4096}); got != 4096 {
		t.Fatalf("block size = %d, want 4096 where no fragment size is told", got)
	}
}
