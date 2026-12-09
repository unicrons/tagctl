package gcp

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	compute "google.golang.org/api/compute/v1"
)

// instance is a Compute Engine instance as tagctl reads it.
type instance struct {
	Name        string
	Zone        string
	Labels      map[string]string
	Fingerprint string
	Created     string
}

// computeAPI is the Compute Engine API the provider uses; restCompute
// implements it, tests fake it.
type computeAPI interface {
	// ListInstances calls each for every instance of the project and returns
	// the zones that could not be read.
	ListInstances(ctx context.Context, project string, each func(instance)) (unreachable []string, err error)
	GetInstance(ctx context.Context, project, zone, name string) (instance, error)
	// SetInstanceLabels replaces the labels and waits for the operation.
	SetInstanceLabels(ctx context.Context, project, zone, name string, labels map[string]string, fingerprint string) error
}

// operationTimeout bounds the wait for a setLabels operation.
const operationTimeout = 2 * time.Minute

// restCompute implements computeAPI with the Compute Engine REST client.
type restCompute struct {
	svc *compute.Service
}

func (c restCompute) ListInstances(ctx context.Context, project string, each func(instance)) ([]string, error) {
	var unreachable []string
	err := c.svc.Instances.AggregatedList(project).Context(ctx).Pages(ctx, func(page *compute.InstanceAggregatedList) error {
		unreachable = append(unreachable, page.Unreachables...)
		for _, scoped := range page.Items {
			for _, inst := range scoped.Instances {
				each(fromCompute(inst))
			}
		}
		return nil
	})
	return unreachable, err
}

func (c restCompute) GetInstance(ctx context.Context, project, zone, name string) (instance, error) {
	inst, err := c.svc.Instances.Get(project, zone, name).Context(ctx).Do()
	if err != nil {
		return instance{}, err
	}
	return fromCompute(inst), nil
}

func (c restCompute) SetInstanceLabels(ctx context.Context, project, zone, name string, labels map[string]string, fingerprint string) error {
	req := &compute.InstancesSetLabelsRequest{Labels: labels, LabelFingerprint: fingerprint}
	if len(labels) == 0 {
		// An empty map is dropped from the JSON; send it so every label goes.
		req.ForceSendFields = []string{"Labels"}
	}
	op, err := c.svc.Instances.SetLabels(project, zone, name, req).Context(ctx).Do()
	if err != nil {
		return err
	}
	return c.wait(ctx, project, zone, op)
}

// wait polls a zonal operation until it is done, so the next fingerprint read
// sees the new labels.
func (c restCompute) wait(ctx context.Context, project, zone string, op *compute.Operation) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	for op.Status != "DONE" {
		var err error
		if op, err = c.svc.ZoneOperations.Wait(project, zone, op.Name).Context(ctx).Do(); err != nil {
			return fmt.Errorf("waiting for operation: %w", err)
		}
	}
	if op.Error != nil && len(op.Error.Errors) > 0 {
		msgs := make([]string, 0, len(op.Error.Errors))
		for _, e := range op.Error.Errors {
			msgs = append(msgs, e.Code+": "+e.Message)
		}
		return fmt.Errorf("operation %s failed: %s", op.Name, strings.Join(msgs, "; "))
	}
	return nil
}

func fromCompute(inst *compute.Instance) instance {
	return instance{
		Name:        inst.Name,
		Zone:        path.Base(inst.Zone),
		Labels:      inst.Labels,
		Fingerprint: inst.LabelFingerprint,
		Created:     inst.CreationTimestamp,
	}
}

// zoneRegion is the region of a zone: europe-west1-b → europe-west1.
func zoneRegion(zone string) string {
	if i := strings.LastIndex(zone, "-"); i > 0 {
		return zone[:i]
	}
	return zone
}
