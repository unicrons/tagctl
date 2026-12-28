package gcp

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	compute "google.golang.org/api/compute/v1"
)

// Compute Engine kinds tagctl labels.
const (
	kindInstances = "instances"
	kindDisks     = "disks"
	// kindSnapshots is listed only to find the disk each snapshot was taken
	// from; snapshots are labelled through restLabels.
	kindSnapshots = "snapshots"
)

// Location scopes of a Compute Engine resource.
const (
	scopeZones   = "zones"
	scopeRegions = "regions"
	scopeGlobal  = "global"
)

// computeRef addresses a zonal or regional Compute Engine resource. Its
// String, <scope>/<location>/<kind>/<name>, is the resource id.
type computeRef struct {
	Scope    string // zones or regions
	Location string // the zone or region
	Kind     string // instances or disks
	Name     string
}

func (r computeRef) String() string {
	if r.Scope == scopeGlobal {
		return scopeGlobal + "/" + r.Kind + "/" + r.Name
	}
	return r.Scope + "/" + r.Location + "/" + r.Kind + "/" + r.Name
}

// region is the region the resource lives in.
func (r computeRef) region() string {
	if r.Scope == scopeZones {
		return zoneRegion(r.Location)
	}
	return r.Location
}

// parseComputeRef splits the full resource name of a resource of the given
// kind: //compute.googleapis.com/projects/<p>/zones/<zone>/<kind>/<name>.
func parseComputeRef(id, kind string) (computeRef, error) {
	host, rest, ok := fullName(id)
	parts := strings.Split(rest, "/")
	if !ok || host != computeHost || len(parts) != 6 || parts[0] != "projects" ||
		(parts[2] != scopeZones && parts[2] != scopeRegions) || parts[4] != kind || parts[3] == "" || parts[5] == "" {
		return computeRef{}, fmt.Errorf("invalid %s id %q, want //%s/projects/<project>/zones/<zone>/%s/<name> or .../regions/<region>/%s/<name>",
			kind, id, computeHost, kind, kind)
	}
	parts = parts[2:]
	return computeRef{Scope: parts[0], Location: parts[1], Kind: parts[2], Name: parts[3]}, nil
}

// labeled is a Compute Engine resource as tagctl reads it.
type labeled struct {
	Ref         computeRef
	Labels      map[string]string
	Fingerprint string
	Created     string
	// Users are the instances a disk is attached to, as URLs.
	Users []string
	// SourceDisk is the disk a snapshot was taken from, as a URL.
	SourceDisk string
}

// computeAPI is the Compute Engine API the provider uses; restCompute
// implements it, tests fake it.
type computeAPI interface {
	// List calls each for every resource of a kind in the project and
	// returns the locations that could not be read.
	List(ctx context.Context, project, kind string, each func(labeled)) (unreachable []string, err error)
	Get(ctx context.Context, project string, ref computeRef) (labeled, error)
	// SetLabels replaces the labels and waits for the operation.
	SetLabels(ctx context.Context, project string, ref computeRef, labels map[string]string, fingerprint string) error
}

// operationTimeout bounds the wait for a setLabels operation.
const operationTimeout = 2 * time.Minute

// restCompute implements computeAPI with the Compute Engine REST client.
type restCompute struct {
	svc *compute.Service
}

func (c restCompute) List(ctx context.Context, project, kind string, each func(labeled)) ([]string, error) {
	var unreachable []string
	switch kind {
	case kindInstances:
		err := c.svc.Instances.AggregatedList(project).Context(ctx).Pages(ctx, func(page *compute.InstanceAggregatedList) error {
			unreachable = append(unreachable, page.Unreachables...)
			for _, scoped := range page.Items {
				for _, inst := range scoped.Instances {
					each(fromInstance(inst))
				}
			}
			return nil
		})
		return unreachable, err
	case kindDisks:
		err := c.svc.Disks.AggregatedList(project).Context(ctx).Pages(ctx, func(page *compute.DiskAggregatedList) error {
			unreachable = append(unreachable, page.Unreachables...)
			for _, scoped := range page.Items {
				for _, disk := range scoped.Disks {
					each(fromDisk(disk))
				}
			}
			return nil
		})
		return unreachable, err
	case kindSnapshots:
		err := c.svc.Snapshots.List(project).Context(ctx).Pages(ctx, func(page *compute.SnapshotList) error {
			for _, snap := range page.Items {
				each(labeled{
					Ref:    computeRef{Scope: scopeGlobal, Location: "global", Kind: kindSnapshots, Name: snap.Name},
					Labels: snap.Labels, Fingerprint: snap.LabelFingerprint, Created: snap.CreationTimestamp, SourceDisk: snap.SourceDisk,
				})
			}
			return nil
		})
		return nil, err
	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
}

func (c restCompute) Get(ctx context.Context, project string, ref computeRef) (labeled, error) {
	switch {
	case ref.Kind == kindInstances && ref.Scope == scopeZones:
		inst, err := c.svc.Instances.Get(project, ref.Location, ref.Name).Context(ctx).Do()
		if err != nil {
			return labeled{}, err
		}
		return fromInstance(inst), nil
	case ref.Kind == kindDisks && ref.Scope == scopeZones:
		disk, err := c.svc.Disks.Get(project, ref.Location, ref.Name).Context(ctx).Do()
		if err != nil {
			return labeled{}, err
		}
		return fromDisk(disk), nil
	case ref.Kind == kindDisks && ref.Scope == scopeRegions:
		disk, err := c.svc.RegionDisks.Get(project, ref.Location, ref.Name).Context(ctx).Do()
		if err != nil {
			return labeled{}, err
		}
		return fromDisk(disk), nil
	default:
		return labeled{}, fmt.Errorf("cannot read %s", ref)
	}
}

func (c restCompute) SetLabels(ctx context.Context, project string, ref computeRef, labels map[string]string, fingerprint string) error {
	// An empty map is dropped from the JSON; send it so every label goes.
	var force []string
	if len(labels) == 0 {
		force = []string{"Labels"}
	}
	var op *compute.Operation
	var err error
	switch {
	case ref.Kind == kindInstances && ref.Scope == scopeZones:
		req := &compute.InstancesSetLabelsRequest{Labels: labels, LabelFingerprint: fingerprint, ForceSendFields: force}
		op, err = c.svc.Instances.SetLabels(project, ref.Location, ref.Name, req).Context(ctx).Do()
	case ref.Kind == kindDisks && ref.Scope == scopeZones:
		req := &compute.ZoneSetLabelsRequest{Labels: labels, LabelFingerprint: fingerprint, ForceSendFields: force}
		op, err = c.svc.Disks.SetLabels(project, ref.Location, ref.Name, req).Context(ctx).Do()
	case ref.Kind == kindDisks && ref.Scope == scopeRegions:
		req := &compute.RegionSetLabelsRequest{Labels: labels, LabelFingerprint: fingerprint, ForceSendFields: force}
		op, err = c.svc.RegionDisks.SetLabels(project, ref.Location, ref.Name, req).Context(ctx).Do()
	default:
		return fmt.Errorf("cannot label %s", ref)
	}
	if err != nil {
		return err
	}
	return c.wait(ctx, project, ref, op)
}

// wait polls the operation until it is done, so the next fingerprint read
// sees the new labels.
func (c restCompute) wait(ctx context.Context, project string, ref computeRef, op *compute.Operation) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	for op.Status != "DONE" {
		var err error
		if ref.Scope == scopeRegions {
			op, err = c.svc.RegionOperations.Wait(project, ref.Location, op.Name).Context(ctx).Do()
		} else {
			op, err = c.svc.ZoneOperations.Wait(project, ref.Location, op.Name).Context(ctx).Do()
		}
		if err != nil {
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

func fromInstance(inst *compute.Instance) labeled {
	return labeled{
		Ref:         computeRef{Scope: scopeZones, Location: path.Base(inst.Zone), Kind: kindInstances, Name: inst.Name},
		Labels:      inst.Labels,
		Fingerprint: inst.LabelFingerprint,
		Created:     inst.CreationTimestamp,
	}
}

func fromDisk(disk *compute.Disk) labeled {
	ref := computeRef{Scope: scopeZones, Location: path.Base(disk.Zone), Kind: kindDisks, Name: disk.Name}
	if disk.Zone == "" {
		ref.Scope, ref.Location = scopeRegions, path.Base(disk.Region)
	}
	return labeled{Ref: ref, Labels: disk.Labels, Fingerprint: disk.LabelFingerprint, Created: disk.CreationTimestamp, Users: disk.Users}
}

// zoneRegion is the region of a zone: europe-west1-b → europe-west1.
func zoneRegion(zone string) string {
	if i := strings.LastIndex(zone, "-"); i > 0 {
		return zone[:i]
	}
	return zone
}
