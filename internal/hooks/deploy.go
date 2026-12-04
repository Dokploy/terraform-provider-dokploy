package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

const (
	DeployStatusDone      = "done"
	DeployStatusError     = "error"
	DeployStatusCancelled = "cancelled"
	DeployStatusTimeout   = "timeout"

	DefaultDeployTimeout = 15 * time.Minute

	clockSkew = 2 * time.Minute
)

// Poll intervals; tests shorten them.
var (
	PollInitial = 5 * time.Second
	PollMax     = 15 * time.Second
)

type DeployRequest struct {
	// Procedure is the deploy mutation, e.g. application.deploy.
	Procedure string
	IDField   string
	ID        string
	// Synchronous procedures (databases) return when the service converged.
	Synchronous bool
	// ListProcedure lists the service's deployments (deployment.all,
	// deployment.allByCompose); it is called with IDField=ID. Used when the
	// deploy response carries no deploymentId.
	ListProcedure string
	// WaitForContainer (synchronous deploys) also waits until a container
	// started by this deploy runs. ReadProcedure returns the service's
	// appName and serverId.
	WaitForContainer bool
	ReadProcedure    string
	Timeout          time.Duration
}

type DeployResult struct {
	Status       string
	DeploymentID string
	// Err is set for anything but a successful deploy. Callers store Status
	// in state and surface Err without tainting the resource.
	Err error
}

// Deploy starts a deploy and waits for it. With a deploymentId in the
// response it polls deployment.one; otherwise it falls back to the newest
// deployment of the service that did not exist before the request.
func Deploy(ctx context.Context, c *client.Client, req DeployRequest) DeployResult {
	if req.Timeout <= 0 {
		req.Timeout = DefaultDeployTimeout
	}
	if req.Synchronous {
		return deploySynchronous(ctx, c, req)
	}
	known := map[string]bool{}
	listed := false
	if req.ListProcedure != "" {
		items, err := listDeployments(ctx, c, req)
		if err == nil {
			listed = true
			for _, d := range items {
				known[d.id] = true
			}
		}
	}
	requestedAt := time.Now().UTC()

	raw, err := c.MutateRaw(ctx, req.Procedure, map[string]any{req.IDField: req.ID})
	if err != nil {
		return DeployResult{Status: DeployStatusError, Err: fmt.Errorf("starting deploy: %w", err)}
	}

	waitCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	if id := deploymentIDFrom(raw); id != "" {
		return waitFor(waitCtx, req, id, func(ctx context.Context) (deployment, bool, error) {
			var d map[string]any
			if err := c.Query(ctx, "deployment.one", map[string]string{"deploymentId": id}, &d); err != nil {
				return deployment{}, false, err
			}
			return toDeployment(d), true, nil
		})
	}
	if req.ListProcedure == "" {
		return DeployResult{Status: DeployStatusDone}
	}
	return waitFor(waitCtx, req, "", func(ctx context.Context) (deployment, bool, error) {
		items, err := listDeployments(ctx, c, req)
		if err != nil {
			return deployment{}, false, err
		}
		var newest deployment
		found := false
		for _, d := range items {
			// Ids seen before the request are older deploys. Only when that
			// listing failed does createdAt decide, with a margin for clock
			// skew between this machine and the server.
			if known[d.id] || (!listed && d.createdAt.Before(requestedAt.Add(-clockSkew))) {
				continue
			}
			if !found || d.createdAt.After(newest.createdAt) {
				newest, found = d, true
			}
		}
		return newest, found, nil
	})
}

type deployment struct {
	id        string
	status    string
	createdAt time.Time
	errorMsg  string
}

func toDeployment(m map[string]any) deployment {
	d := deployment{}
	d.id, _ = m["deploymentId"].(string)
	d.status, _ = m["status"].(string)
	d.errorMsg, _ = m["errorMessage"].(string)
	if s, ok := m["createdAt"].(string); ok {
		d.createdAt, _ = time.Parse(time.RFC3339Nano, s)
	}
	return d
}

func listDeployments(ctx context.Context, c *client.Client, req DeployRequest) ([]deployment, error) {
	var items []map[string]any
	if err := c.Query(ctx, req.ListProcedure, map[string]string{req.IDField: req.ID}, &items); err != nil {
		return nil, err
	}
	out := make([]deployment, 0, len(items))
	for _, m := range items {
		out = append(out, toDeployment(m))
	}
	return out, nil
}

func deploymentIDFrom(raw []byte) string {
	var v struct {
		DeploymentID string `json:"deploymentId"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v.DeploymentID
}

func waitFor(ctx context.Context, req DeployRequest, id string, poll func(context.Context) (deployment, bool, error)) DeployResult {
	interval := PollInitial
	lastID := id
	for {
		d, found, err := poll(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			tflog.Warn(ctx, "polling deployment failed, retrying", map[string]any{"error": err.Error()})
		case found:
			lastID = d.id
			switch d.status {
			case DeployStatusDone:
				return DeployResult{Status: DeployStatusDone, DeploymentID: d.id}
			case DeployStatusError, DeployStatusCancelled:
				msg := fmt.Sprintf("deployment %s finished with status %q", d.id, d.status)
				if d.errorMsg != "" {
					msg += ": " + d.errorMsg
				}
				return DeployResult{Status: d.status, DeploymentID: d.id, Err: errors.New(msg + ". See the deployment logs in Dokploy.")}
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return DeployResult{Status: DeployStatusTimeout, DeploymentID: lastID,
					Err: fmt.Errorf("deploy did not finish within %s; it keeps running in Dokploy, and the next plan proposes a redeploy while deploy_on_change is true", req.Timeout)}
			}
			return DeployResult{Status: DeployStatusError, DeploymentID: lastID, Err: ctx.Err()}
		case <-time.After(interval):
		}
		interval = min(interval*3/2, PollMax)
	}
}
