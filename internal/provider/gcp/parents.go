package gcp

import (
	"context"
	"strings"

	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/types"
)

// projectType is the type of a project's own labels.
const projectType = "google_project"

// parentLinks are the parents the scan found, by full resource name: the
// instance a disk is attached to and the disk a snapshot was taken from.
type parentLinks struct {
	attachedInstance map[string]string
	sourceVolume     map[string]string
}

func newParentLinks() parentLinks {
	return parentLinks{attachedInstance: map[string]string{}, sourceVolume: map[string]string{}}
}

// addDisk records the instance a disk is attached to, when it is attached
// to exactly one.
func (l parentLinks) addDisk(project string, d labeled) {
	if len(d.Users) == 1 {
		if instance := computeName(d.Users[0]); instance != "" {
			l.attachedInstance[computeID(project, d.Ref)] = instance
		}
	}
}

// addSnapshot records the disk a snapshot was taken from.
func (l parentLinks) addSnapshot(project string, s labeled) {
	if disk := computeName(s.SourceDisk); disk != "" {
		l.sourceVolume[computeID(project, s.Ref)] = disk
	}
}

// findParents lists the disks and snapshots again to read what Cloud Asset
// Inventory does not return: which instance a disk is attached to and which
// disk a snapshot comes from. It is only called when the scan found some, and
// a failure only costs the parents, so it is logged, not returned.
func (p *Provider) findParents(ctx context.Context, resources []types.Resource, links parentLinks) {
	var disks, snapshots bool
	for _, r := range resources {
		disks = disks || r.Type == ResourceTypeDisk
		snapshots = snapshots || r.Type == "google_compute_snapshot"
	}
	if disks {
		if _, err := p.compute.List(ctx, p.project, kindDisks, func(d labeled) { links.addDisk(p.project, d) }); err != nil {
			log.Debug("GCP: Attached instances of the disks of %s not read: %v", p.project, err)
		}
	}
	if snapshots {
		if _, err := p.compute.List(ctx, p.project, kindSnapshots, func(s labeled) { links.addSnapshot(p.project, s) }); err != nil {
			log.Debug("GCP: Source disks of the snapshots of %s not read: %v", p.project, err)
		}
	}
}

// linkParents records in each resource the Identity of its parents that the
// scan also found: its project, the instance a disk is attached to and the
// disk a snapshot was taken from.
func linkParents(resources []types.Resource, links parentLinks) {
	byID := make(map[string]int, len(resources))
	project := -1
	for i, r := range resources {
		byID[r.ID] = i
		if r.Type == projectType {
			project = i
		}
	}
	link := func(i int, relation, parentID string) {
		j, ok := byID[parentID]
		if !ok || j == i {
			return
		}
		if resources[i].Parents == nil {
			resources[i].Parents = map[string]string{}
		}
		resources[i].Parents[relation] = resources[j].Identity()
	}
	for i := range resources {
		if project >= 0 {
			link(i, types.RelationProject, resources[project].ID)
		}
		if parent, ok := links.attachedInstance[resources[i].ID]; ok {
			link(i, types.RelationAttachedInstance, parent)
		}
		if parent, ok := links.sourceVolume[resources[i].ID]; ok {
			link(i, types.RelationSourceVolume, parent)
		}
	}
}

// computeName turns a Compute Engine URL
// (https://www.googleapis.com/compute/v1/projects/p/zones/z/instances/i) into
// its full resource name.
func computeName(url string) string {
	for _, version := range []string{"/compute/v1/", "/compute/beta/", "/compute/alpha/"} {
		if _, path, ok := strings.Cut(url, version); ok && strings.HasPrefix(path, "projects/") {
			return "//" + computeHost + "/" + path
		}
	}
	return ""
}
