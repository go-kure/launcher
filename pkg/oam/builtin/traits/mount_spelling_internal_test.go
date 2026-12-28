package traits

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// Two spellings of one directory are one path to the shared check: the second
// mount would hide the first (go-kure/launcher#2131).
func TestCheckContainerMountPath_Spelling(t *testing.T) {
	c := &corev1.Container{
		VolumeMounts:  []corev1.VolumeMount{{Name: "a", MountPath: "/etc/app"}, {Name: "rel", MountPath: "data"}},
		VolumeDevices: []corev1.VolumeDevice{{Name: "disk", DevicePath: "/dev/disk"}},
	}
	for path, want := range map[string][]string{
		"/etc/app":      {`mountPath "/etc/app" is already used by volume "a" on the workload; `},
		"/etc/app/":     {`mountPath "/etc/app/" is already used by volume "a"`, `which mounts it as "/etc/app"`},
		"/etc//app":     {`is already used by volume "a"`},
		"/etc/x/../app": {`is already used by volume "a"`},
		"/data":         {`is already used by volume "rel"`, `which mounts it as "data"`},
		"/dev/disk/":    {`is already the devicePath of block volume "disk"`, `written "/dev/disk"`},
		"/etc/app2":     nil,
		"/etc":          nil,
		"/etc/app/sub":  nil,
	} {
		err := checkContainerMountPath(c, path, "volume", "change it")
		if want == nil {
			if err != nil {
				t.Errorf("%q: %v", path, err)
			}
			continue
		}
		for _, w := range want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%q: err = %v, want %q", path, err, w)
			}
		}
	}
}
