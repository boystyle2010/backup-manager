package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/boystyle2010/backup-manager/internal/docker"
)

// recreateHostKeys are the HostConfig fields a recreated container keeps (besides NetworkMode and
// Privileged). Mounts are named volumes and --mount entries, which Binds does not list.
var recreateHostKeys = []string{"Binds", "PortBindings", "RestartPolicy", "Devices", "CapAdd", "CapDrop", "ExtraHosts",
	"Mounts", "Tmpfs", "DeviceRequests", "ShmSize", "SecurityOpt", "Runtime", "Sysctls",
	"Memory", "MemorySwap", "MemoryReservation", "MemorySwappiness"}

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
