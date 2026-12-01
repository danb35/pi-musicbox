package system

import "testing"

func TestReadOnlyDetection(t *testing.T) {
	rw := "/dev/mmcblk0p2 / ext4 rw,noatime 0 0\n/dev/mmcblk0p1 /boot/firmware vfat rw 0 0\n"
	ro := "overlayroot / overlay rw,relatime,lowerdir=/media/root-ro,upperdir=/media/root-rw/overlay 0 0\n/dev/mmcblk0p3 /data ext4 rw 0 0\n"
	if rootIsOverlay(rw) || !rootIsOverlay(ro) {
		t.Error("root overlay detection")
	}
	if !cmdlineOverlay("console=serial0,115200 overlayroot=tmpfs root=PARTUUID=1-02 rootwait") {
		t.Error("cmdline with overlay")
	}
	if cmdlineOverlay("console=serial0,115200 root=PARTUUID=1-02 rootwait") || cmdlineOverlay("overlayroot=disabled") {
		t.Error("cmdline without overlay")
	}
	if hasMount(rw, "/data") || !hasMount(ro, "/data") {
		t.Error("/data mount detection")
	}
}
