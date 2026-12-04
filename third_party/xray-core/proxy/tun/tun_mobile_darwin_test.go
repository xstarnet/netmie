//go:build darwin && !ios

package tun

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestMobileTunOwnsOnlyDuplicate(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[0])
	defer unix.Close(pair[1])
	for range 2 {
		device, err := newMobileTun(&Config{MTU: 1280}, pair[0])
		if err != nil {
			t.Fatal(err)
		}
		fd := device.(*DarwinTun).tunFd
		if fd == pair[0] {
			t.Fatal("读包实例必须持有副本")
		}
		if err := device.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != unix.EBADF {
			t.Fatalf("副本未关闭：%v", err)
		}
		if _, err := unix.FcntlInt(uintptr(pair[0]), unix.F_GETFD, 0); err != nil {
			t.Fatalf("系统 FD 不可复用：%v", err)
		}
	}
}
