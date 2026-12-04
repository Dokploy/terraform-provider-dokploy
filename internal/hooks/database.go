package hooks

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// ConnectionParams are the parts of a database's internal connection URL.
type ConnectionParams struct {
	Engine      string
	User        string
	Password    string
	Host        string
	Port        int64
	Database    string
	ReplicaSets bool
}

// ConnectionURL builds the internal connection URL in the format the Dokploy
// UI shows, with user and password percent-encoded.
func ConnectionURL(p ConnectionParams) string {
	auth := PercentEncode(p.User) + ":" + PercentEncode(p.Password)
	hostPort := fmt.Sprintf("%s:%d", p.Host, p.Port)
	switch p.Engine {
	case "postgres":
		return fmt.Sprintf("postgresql://%s@%s/%s", auth, hostPort, PercentEncode(p.Database))
	case "mysql", "mariadb":
		return fmt.Sprintf("%s://%s@%s/%s", p.Engine, auth, hostPort, PercentEncode(p.Database))
	case "mongo":
		u := fmt.Sprintf("mongodb://%s@%s/?authSource=admin", auth, hostPort)
		if !p.ReplicaSets {
			u += "&directConnection=true"
		}
		return u
	case "redis":
		return fmt.Sprintf("redis://default:%s@%s", PercentEncode(p.Password), hostPort)
	}
	return ""
}

// PercentEncode escapes everything but RFC 3986 unreserved characters, which
// every URL parser decodes the same way (url.UserPassword leaves sub-delims
// such as ';' and '&' alone, and some drivers split on them).
func PercentEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

var postgresTag = regexp.MustCompile(`postgres:(\d+)`)

// PostgresMajor returns the major version in a postgres image tag
// ("postgres:18.1" -> 18), mirroring Dokploy's getMountPath. ok is false
// when the tag carries no version.
func PostgresMajor(image string) (int, bool) {
	m := postgresTag.FindStringSubmatch(image)
	if m == nil {
		return 0, false
	}
	v, err := strconv.Atoi(m[1])
	return v, err == nil
}

// IsConvergenceTimeout reports a deploy that started the service but gave up
// waiting for its task after Dokploy's fixed 45 seconds. Dokploy wraps the
// ServiceConvergenceError in a generic INTERNAL_SERVER_ERROR, so its
// message is the only signal.
func IsConvergenceTimeout(err error) bool {
	return err != nil && strings.Contains(err.Error(), "did not converge")
}

// deploySynchronous runs a deploy procedure that returns when the service
// converged (databases) and, with WaitForContainer, waits within the
// timeout until a container created by this deploy runs the planned image.
func deploySynchronous(ctx context.Context, c *client.Client, req DeployRequest) DeployResult {
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	var w containerWait
	if req.WaitForContainer {
		var svc struct {
			AppName           string  `json:"appName"`
			ServerID          *string `json:"serverId"`
			DockerImage       string  `json:"dockerImage"`
			ApplicationStatus string  `json:"applicationStatus"`
		}
		if err := c.Query(ctx, req.ReadProcedure, map[string]string{req.IDField: req.ID}, &svc); err != nil {
			return DeployResult{Status: DeployStatusError, Err: fmt.Errorf("reading the service before deploy: %w", err)}
		}
		w = containerWait{appName: svc.AppName, image: svc.DockerImage, before: map[string]bool{}}
		if svc.ServerID != nil {
			w.serverID = *svc.ServerID
		}
		// Every deploy force-updates the swarm service, so the containers
		// that exist now belong to earlier deploys. Dokploy answers [] when
		// docker fails, so an empty listing of a service that ran before
		// cannot be trusted: container uptime decides instead.
		items, err := listContainers(ctx, c, w.appName, w.serverID)
		for _, it := range items {
			w.before[it.key()] = true
		}
		w.started = time.Now()
		w.untrusted = err != nil || (len(items) == 0 && svc.ApplicationStatus != "idle")
	}

	_, deployErr := c.MutateRaw(ctx, req.Procedure, map[string]any{req.IDField: req.ID})
	if deployErr != nil && !(req.WaitForContainer && IsConvergenceTimeout(deployErr)) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return DeployResult{Status: DeployStatusTimeout, Err: fmt.Errorf("deploy did not finish within %s; it keeps running in Dokploy", req.Timeout)}
		}
		return DeployResult{Status: DeployStatusError, Err: fmt.Errorf("deploy failed: %w", deployErr)}
	}
	if !req.WaitForContainer {
		return DeployResult{Status: DeployStatusDone}
	}
	running, err := w.wait(ctx, c)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return DeployResult{Status: DeployStatusTimeout, Err: fmt.Errorf("no container of %s started by this deploy with image %s kept running within %s; check the service in Dokploy (swarm may have rolled back)", w.appName, w.image, req.Timeout)}
		}
		return DeployResult{Status: DeployStatusError, Err: err}
	}
	if deployErr == nil {
		return DeployResult{Status: DeployStatusDone}
	}
	if !running {
		return DeployResult{Status: DeployStatusError, Err: fmt.Errorf("deploy failed: %w", deployErr)}
	}
	// Dokploy marked the service as failed when its own 45 second wait ran
	// out (swarm can be slow to schedule); a container of this deploy runs
	// now, so record the real outcome.
	router, _, _ := strings.Cut(req.Procedure, ".")
	status := map[string]any{req.IDField: req.ID, "applicationStatus": DeployStatusDone}
	if _, err := c.MutateRaw(ctx, router+".changeStatus", status); err != nil {
		tflog.Warn(ctx, "could not mark the database as deployed in Dokploy", map[string]any{"error": err.Error()})
	}
	return DeployResult{Status: DeployStatusDone}
}

type containerInfo struct {
	ContainerID string `json:"containerId"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Status      string `json:"status"`
}

func (c containerInfo) key() string {
	if c.ContainerID != "" {
		return c.ContainerID
	}
	return c.Name
}

func listContainers(ctx context.Context, c *client.Client, appName, serverID string) ([]containerInfo, error) {
	params := map[string]string{"appName": appName}
	if serverID != "" {
		params["serverId"] = serverID
	}
	var items []containerInfo
	err := c.Query(ctx, "docker.getContainersByAppNameMatch", params, &items)
	return items, err
}

// containerWait identifies the container a deploy started: not listed
// before it (or, when that listing was untrusted, up for less time than the
// deploy has taken), running the planned image, and still running one poll
// later, so a swarm rollback or a crash loop that briefly runs the old spec
// does not count.
type containerWait struct {
	appName, serverID, image string
	before                   map[string]bool
	untrusted                bool
	started                  time.Time
}

type containerInspect struct {
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
}

type inspectResult int

const (
	inspectMatch inspectResult = iota
	inspectMismatch
	inspectUnknown
)

// wait reports whether it saw such a container. It only fails when ctx
// ends; a listing error (for example a key without service read
// permission) ends the wait with running = false.
func (w containerWait) wait(ctx context.Context, c *client.Client) (running bool, err error) {
	interval := PollInitial
	candidate := ""
	inspectable := true
	for {
		items, err := listContainers(ctx, c, w.appName, w.serverID)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			tflog.Warn(ctx, "could not list containers to confirm the database is running", map[string]any{"error": err.Error()})
			return false, nil
		}
		next := ""
		for _, it := range items {
			if !strings.HasPrefix(it.Name, w.appName+".") || it.State != "running" || w.before[it.key()] {
				continue
			}
			if w.untrusted {
				// Uptime is relative to the docker host clock, so clock skew
				// between it and Terraform does not matter.
				up, ok := upFor(it.Status)
				if !ok {
					continue
				}
				if up > time.Since(w.started)+uptimeSlack {
					w.before[it.key()] = true
					continue
				}
			}
			switch w.inspect(ctx, c, it.ContainerID, &inspectable) {
			case inspectUnknown:
				continue
			case inspectMismatch:
				w.before[it.key()] = true
				continue
			}
			if it.key() == candidate {
				return true, nil
			}
			if next == "" {
				next = it.key()
			}
		}
		candidate = next
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(interval):
		}
		interval = min(interval*3/2, PollMax)
	}
}

// inspect checks the container runs the planned image. Without docker read
// permission the image is not checked and only stability decides.
func (w containerWait) inspect(ctx context.Context, c *client.Client, containerID string, inspectable *bool) inspectResult {
	if !*inspectable || containerID == "" {
		return inspectMatch
	}
	params := map[string]string{"containerId": containerID}
	if w.serverID != "" {
		params["serverId"] = w.serverID
	}
	var info *containerInspect
	if err := c.Query(ctx, "docker.getConfig", params, &info); err != nil {
		if code := client.StatusCode(err); code == 401 || code == 403 {
			tflog.Warn(ctx, "cannot inspect containers (needs docker read permission); not checking the deployed image, so a swarm rollback will not be detected", map[string]any{"error": err.Error()})
			*inspectable = false
			return inspectMatch
		}
		return inspectUnknown
	}
	if info == nil || !info.State.Running {
		return inspectUnknown
	}
	if w.image != "" && !sameImage(info.Config.Image, w.image) {
		return inspectMismatch
	}
	return inspectMatch
}

// uptimeSlack covers the request latency between the listing that starts
// the clock and docker measuring uptime.
const uptimeSlack = 10 * time.Second

// upFor parses the lower bound of the uptime in a `docker ps` status such as
// "Up 5 seconds (healthy)", as written by go-units HumanDuration: exact
// seconds, whole minutes truncated, hours rounded to the nearest one.
func upFor(status string) (time.Duration, bool) {
	rest, ok := strings.CutPrefix(status, "Up ")
	if !ok {
		return 0, false
	}
	rest, _, _ = strings.Cut(rest, " (")
	switch rest {
	case "Less than a second":
		return 0, true
	case "About a minute":
		return time.Minute, true
	case "About an hour":
		return time.Hour, true
	}
	n, unit, ok := strings.Cut(rest, " ")
	v, err := strconv.Atoi(n)
	if !ok || err != nil {
		return 0, false
	}
	switch strings.TrimSuffix(unit, "s") {
	case "second":
		return time.Duration(v) * time.Second, true
	case "minute":
		return time.Duration(v) * time.Minute, true
	case "hour":
		return time.Duration(v)*time.Hour - 30*time.Minute, true
	case "day":
		return time.Duration(v) * 24 * time.Hour, true
	case "week":
		return time.Duration(v) * 7 * 24 * time.Hour, true
	case "month":
		return time.Duration(v) * 30 * 24 * time.Hour, true
	case "year":
		return time.Duration(v) * 365 * 24 * time.Hour, true
	}
	return 0, false
}

// sameImage compares image references the way swarm writes them into the
// task spec (pinned digest, implicit docker.io/library).
func sameImage(running, planned string) bool {
	norm := func(s string) string {
		s, _, _ = strings.Cut(s, "@")
		s = strings.TrimPrefix(s, "docker.io/")
		s = strings.TrimPrefix(s, "library/")
		if !strings.Contains(s[strings.LastIndex(s, "/")+1:], ":") {
			s += ":latest"
		}
		return s
	}
	return norm(running) == norm(planned)
}
