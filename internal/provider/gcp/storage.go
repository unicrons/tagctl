package gcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	storage "google.golang.org/api/storage/v1"
)

// bucket is a Cloud Storage bucket as tagctl reads it.
type bucket struct {
	Name           string
	Location       string // lowercased: europe-west1, eu, nam4
	Labels         map[string]string
	Metageneration int64
	Created        string
	// ProjectNumber is the number of the project that owns the bucket.
	ProjectNumber string
}

// storageAPI is the Cloud Storage API the provider uses; restStorage
// implements it, tests fake it.
type storageAPI interface {
	ListBuckets(ctx context.Context, project string, each func(bucket)) error
	GetBucket(ctx context.Context, name string) (bucket, error)
	// PatchBucketLabels sets and deletes labels, only if the bucket's
	// metadata is still at that metageneration.
	PatchBucketLabels(ctx context.Context, name string, set map[string]string, remove []string, metageneration int64) error
}

// restStorage implements storageAPI with the Cloud Storage JSON API.
type restStorage struct {
	svc *storage.Service
}

func (s restStorage) ListBuckets(ctx context.Context, project string, each func(bucket)) error {
	return s.svc.Buckets.List(project).Projection("noAcl").Context(ctx).Pages(ctx, func(page *storage.Buckets) error {
		for _, b := range page.Items {
			each(fromBucket(b))
		}
		return nil
	})
}

func (s restStorage) GetBucket(ctx context.Context, name string) (bucket, error) {
	b, err := s.svc.Buckets.Get(name).Projection("noAcl").Context(ctx).Do()
	if err != nil {
		return bucket{}, err
	}
	return fromBucket(b), nil
}

func (s restStorage) PatchBucketLabels(ctx context.Context, name string, set map[string]string, remove []string, metageneration int64) error {
	patch := &storage.Bucket{Labels: set}
	// The patch merges label keys; a key sent as null is deleted.
	for _, key := range remove {
		patch.NullFields = append(patch.NullFields, "Labels."+key)
	}
	if len(set) == 0 && len(remove) == 0 {
		return nil
	}
	_, err := s.svc.Buckets.Patch(name, patch).IfMetagenerationMatch(metageneration).Projection("noAcl").Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("patch labels: %w", err)
	}
	return nil
}

func fromBucket(b *storage.Bucket) bucket {
	return bucket{
		Name:           b.Name,
		Location:       strings.ToLower(b.Location),
		Labels:         b.Labels,
		Metageneration: b.Metageneration,
		Created:        b.TimeCreated,
		ProjectNumber:  strconv.FormatUint(b.ProjectNumber, 10),
	}
}
