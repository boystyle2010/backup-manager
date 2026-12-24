package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/docker"
)

// recreateHostKeys are the HostConfig fields a recreated container keeps (besides NetworkMode and
// Privileged). Mounts are named volumes and --mount entries, which Binds does not list.
var recreateHostKeys = []string{"Binds", "PortBindings", "RestartPolicy", "Devices", "CapAdd", "CapDrop", "ExtraHosts",
	"Mounts", "Tmpfs", "DeviceRequests", "ShmSize", "SecurityOpt", "Runtime", "Sysctls",
	"Memory", "MemorySwap", "MemoryReservation", "MemorySwappiness"}

// keepVolumes attaches the volumes that HostConfig does not name: anonymous ones (VOLUME in the image,
// "-v /path", a volume mount without a source) are only in the "Mounts" of inspect. Without this the new
// container gets a fresh empty volume while the restored data sits in the old one.
func keepVolumes(hc, spec map[string]any) {
	binds, _ := hc["Binds"].([]any)
	named := map[string]bool{} // container paths that already have a source
	for _, b := range binds {
		if parts := strings.Split(fmt.Sprint(b), ":"); len(parts) > 1 {
			named[path.Clean(parts[1])] = true
		}
	}
	var mounts []any // without the volume entries that have no source: they come back as binds
	list, _ := hc["Mounts"].([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		if str(m, "Type") == "volume" && str(m, "Source") == "" {
			continue
		}
		named[path.Clean(str(m, "Target"))] = true
		mounts = append(mounts, x)
	}
	add := []any{}
	all, _ := spec["Mounts"].([]any)
	for _, x := range all {
		m, _ := x.(map[string]any)
		name, dest := str(m, "Name"), str(m, "Destination")
		if str(m, "Type") != "volume" || name == "" || dest == "" || named[path.Clean(dest)] {
			continue
		}
		b := name + ":" + dest
		if rw, ok := m["RW"].(bool); ok && !rw {
			b += ":ro"
		}
		add = append(add, b)
	}
	if len(add) == 0 {
		return
	}
	hc["Binds"] = append(append([]any{}, binds...), add...)
	delete(hc, "Mounts")
	if len(mounts) > 0 {
		hc["Mounts"] = mounts
	}
}

// parkedName is a free name for the old container while its replacement is created.
func (e *Engine) parkedName(ctx context.Context, app string) (string, error) {
	for i := 0; i < 5; i++ {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		name := app + "-cbm-old-" + hex.EncodeToString(b[:])
		_, err := e.Docker.Inspect(ctx, name)
		if errors.Is(err, docker.ErrNotFound) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("no free container name")
}

// replaceContainer renames the stopped old container, creates and starts the new one, and only then
// removes the old one. On any failure the new container is removed and the old one gets its name back
// (the caller starts it again). warn is set when everything worked but the old one could not be removed.
func (e *Engine) replaceContainer(ctx context.Context, app, oldID string, spec map[string]any) (warn string, err error) {
	parked, err := e.parkedName(ctx, app)
	if err != nil {
		return "", err
	}
	if err := e.Docker.Rename(ctx, oldID, parked); err != nil {
		return "", err
	}
	newID, err := e.recreate(ctx, app, spec)
	if err != nil {
		// not ctx: a cancelled task must still put the old container back
		bg, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if newID != "" {
			if rerr := e.Docker.Remove(bg, newID); rerr != nil && !errors.Is(rerr, docker.ErrNotFound) {
				logf("[restore] could not remove the failed new container of %s: %v", app, rerr)
			}
		}
		if rerr := e.Docker.Rename(bg, oldID, app); rerr != nil {
			return "", fmt.Errorf("%w; container cũ vẫn còn với tên %s, chưa đổi lại được: %v", err, parked, rerr)
		}
		return "", fmt.Errorf("Không tạo lại được container, đã giữ container cũ: %w", err)
	}
	if err := e.Docker.Remove(ctx, oldID); err != nil && !errors.Is(err, docker.ErrNotFound) {
		logf("[restore] could not remove the old container %s: %v", parked, err)
		return "Chưa xoá được container cũ " + parked + ", hãy xoá tay.", nil
	}
	return "", nil
}
