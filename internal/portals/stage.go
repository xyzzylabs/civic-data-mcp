package portals

import (
	"context"
	"os"
	"path/filepath"
)

// StageOne verifies the original catalog capture in store but saves the
// expansion only in a private temporary directory supplied by the caller.
// SaveSample replays the downloaded bytes before and after the local write.
func (e *Engine) StageOne(ctx context.Context, store, staging, id string, page ExpansionPage) (ExpansionReceipt, error) {
	if err := checkStage(ctx, store, staging); err != nil {
		return ExpansionReceipt{}, err
	}
	return expandOneInto(ctx, store, staging, id, page, e.download)
}

func checkStage(ctx context.Context, store, staging string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dest, err := os.Lstat(filepath.Clean(store))
	src, stageErr := os.Lstat(filepath.Clean(staging))
	if store == "" || staging == "" || err != nil || stageErr != nil || !src.IsDir() || !dest.IsDir() || os.SameFile(src, dest) {
		return fail("store_error", "expected distinct local store and staging directories")
	}
	for _, root := range []string{store, staging} {
		info, err := os.Lstat(filepath.Join(root, sampleDir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() || os.SameFile(info, src) || os.SameFile(info, dest) {
			return fail("store_error", "invalid sample directory")
		}
	}
	return nil
}

// PublishSamples verifies the whole staged batch before making any sample
// visible. Each link is atomic, but the batch is not an atomic directory swap.
// Reuse existing verified pages. For a nonempty batch, run the optional
// read-only verify callback against the installed store before committing.
// On failure, remove only links made by this call that still refer to the
// verified staged inodes.
func PublishSamples(ctx context.Context, store, staging string, ids []string, verify func() error) error {
	if len(ids) == 0 {
		return ctx.Err()
	}
	if err := checkStage(ctx, store, staging); err != nil {
		return err
	}
	diskErr := fail("store_error", "cannot install staged expansion")
	src, dst := filepath.Join(staging, sampleDir), filepath.Join(store, sampleDir)
	staged := make(map[string]os.FileInfo, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := ReadSample(ctx, staging, id); err != nil {
			return err
		}
		name := id + ".json"
		info, err := os.Lstat(filepath.Join(src, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0400 {
			return diskErr
		}
		staged[id] = info
		if _, err = os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			if _, err := ReadSample(ctx, store, id); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Mkdir(dst, 0700); err != nil && !os.IsExist(err) {
		return diskErr
	}
	dir, err := os.Lstat(dst)
	if err != nil || !dir.IsDir() {
		return diskErr
	}

	created := map[string]os.FileInfo{}
	complete := false
	defer func() {
		if complete {
			return
		}
		if now, err := os.Lstat(dst); err == nil && os.SameFile(dir, now) {
			for path, owner := range created {
				if st, err := os.Lstat(path); err == nil && os.SameFile(st, owner) {
					_ = os.Remove(path)
				}
			}
		}
	}()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := id + ".json"
		from, path := filepath.Join(src, name), filepath.Join(dst, name)
		if now, err := os.Lstat(dst); err != nil || !os.SameFile(dir, now) {
			return diskErr
		}
		if info, err := os.Lstat(from); err != nil || !os.SameFile(staged[id], info) || info.Mode().Perm() != 0400 {
			return diskErr
		}
		if err := os.Link(from, path); err == nil {
			created[path] = staged[id]
			if info, err := os.Lstat(path); err != nil || !os.SameFile(staged[id], info) || info.Mode().Perm() != 0400 {
				return diskErr
			}
		} else if !os.IsExist(err) {
			return diskErr
		}
		if _, err := ReadSample(ctx, store, id); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if verify != nil {
		if err := verify(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	complete = true
	return nil
}
