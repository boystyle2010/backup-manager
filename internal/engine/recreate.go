package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/docker"
)

// containerBody builds the create request from the inspect data: all of Config and HostConfig, except
// what inspect fills in by itself or what the daemon refuses to get back.
func containerBody(spec map[string]any, net string) map[string]any {
	cfg, _ := spec["Config"].(map[string]any)
	host, _ := spec["HostConfig"].(map[string]any)
	body, hc := map[string]any{}, map[string]any{}
	for k, v := range cfg {
		if v != nil {
			body[k] = v
		}
	}
	for k, v := range host {
		if v != nil {
			hc[k] = v
		}
	}
	for _, k := range []string{"AttachStdin", "AttachStdout", "AttachStderr"} { // of the "docker run" that made it
		body[k] = false
	}
	delete(hc, "ContainerIDFile")
	for _, k := range []string{"MaskedPaths", "ReadonlyPaths"} {
		// the daemon's own list, which may be longer in a newer version. Only an empty one was asked for.
		if l, _ := hc[k].([]any); len(l) > 0 {
			delete(hc, k)
		}
	}
	hc["NetworkMode"] = net
	shared := strings.HasPrefix(net, "container:")
	if uts, _ := hc["UTSMode"].(string); shared || uts == "host" { // inspect shows the borrowed name
		delete(body, "Hostname")
		delete(body, "Domainname")
	}
	if shared {
		delete(body, "ExposedPorts")
	}
	keepVolumes(hc, spec)
	body["HostConfig"] = hc
	return body
}

// endpoint is one network of a container, with the settings the user chose.
type endpoint struct {
	net string
	cfg map[string]any
}

// endpoints returns the network of NetworkMode first, then the others by name. Addresses that Docker
// handed out are not kept, fixed ones (IPAMConfig) are.
func endpoints(spec map[string]any, net string) []endpoint {
	first := endpoint{net, map[string]any{}}
	if strings.HasPrefix(net, "container:") || net == "host" || net == "none" {
		return []endpoint{first}
	}
	short := cut(str(spec, "Id"), 12)
	ns, _ := spec["NetworkSettings"].(map[string]any)
	nets, _ := ns["Networks"].(map[string]any)
	var others []endpoint
	for name, x := range nets {
		m, _ := x.(map[string]any)
		c := map[string]any{}
		for _, k := range []string{"IPAMConfig", "Links", "DriverOpts", "GwPriority"} {
			switch v := m[k].(type) {
			case nil:
			case map[string]any:
				if len(v) > 0 {
					c[k] = v
				}
			default:
				c[k] = v
			}
		}
		var aliases []any
		list, _ := m["Aliases"].([]any)
		for _, a := range list {
			if a != short { // added by Docker itself
				aliases = append(aliases, a)
			}
		}
		if len(aliases) > 0 {
			c["Aliases"] = aliases
		}
		if name == net || net == "default" && name == "bridge" || str(m, "NetworkID") == net && net != "" {
			first.cfg = c
		} else if name != "host" && name != "none" {
			others = append(others, endpoint{name, c})
		}
	}
	sort.Slice(others, func(i, j int) bool { return others[i].net < others[j].net })
	cfg, _ := spec["Config"].(map[string]any)
	if mac := str(cfg, "MacAddress"); mac != "" {
		first.cfg["MacAddress"] = mac
	}
	return append([]endpoint{first}, others...)
}

func (e *Engine) ensureImage(ctx context.Context, spec map[string]any) error {
	cfg, _ := spec["Config"].(map[string]any)
	image := str(cfg, "Image")
	if ok, err := e.Docker.ImageExists(ctx, image); err != nil || ok {
		return err
	}
	return e.Docker.Pull(ctx, image)
}

// recreate creates and starts the container from container_spec.json. id is set once it was created,
// also when a later step failed. note tells about networks that had to be made anew.
func (e *Engine) recreate(ctx context.Context, app string, spec map[string]any) (id, note string, err error) {
	host, _ := spec["HostConfig"].(map[string]any)
	net := str(host, "NetworkMode")
	if net == "" {
		net = "bridge"
	}
	eps := endpoints(spec, net)
	names, err := e.Docker.NetworkNames(ctx)
	if err != nil {
		return "", "", err
	}
	have := map[string]bool{"bridge": true, "host": true, "none": true, "default": true}
	for _, n := range names {
		have[n] = true
	}
	var made []string
	for _, ep := range eps {
		if have[ep.net] || strings.HasPrefix(ep.net, "container:") {
			continue
		}
		if err := e.Docker.NetworkCreate(ctx, ep.net); err != nil {
			return "", "", err
		}
		made = append(made, ep.net)
		delete(ep.cfg, "IPAMConfig") // a fixed address needs the subnet of the lost network
	}
	if len(made) > 0 {
		note = " Đã tạo lại mạng còn thiếu với cấu hình mặc định (không có dải IP, IP cố định cũ): " + strings.Join(made, ", ") + "."
	}
	if err := e.ensureImage(ctx, spec); err != nil {
		return "", "", err
	}
	body := containerBody(spec, net)
	if len(eps[0].cfg) > 0 {
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{net: eps[0].cfg}}
	}
	if id, err = e.Docker.Create(ctx, app, body); err != nil {
		return "", "", err
	}
	for _, ep := range eps[1:] { // not in the create request: Docker before 25 takes only one there
		if err := e.Docker.NetworkConnect(ctx, ep.net, id, ep.cfg); err != nil {
			return id, "", fmt.Errorf("network %s: %w", ep.net, err)
		}
	}
	return id, note, e.Docker.Start(ctx, id)
}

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
// (the caller starts it again). warn is a note for the user when everything worked.
func (e *Engine) replaceContainer(ctx context.Context, app, oldID string, spec map[string]any) (warn string, err error) {
	parked, err := e.parkedName(ctx, app)
	if err != nil {
		return "", err
	}
	if err := e.Docker.Rename(ctx, oldID, parked); err != nil {
		return "", err
	}
	newID, note, err := e.recreate(ctx, app, spec)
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
		return note + " Chưa xoá được container cũ " + parked + ", hãy xoá tay.", nil
	}
	return note, nil
}
