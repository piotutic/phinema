package metadata

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/piotutic/phinema/internal/store"
)

// download fetches the images of m that are not on disk yet. An image that
// cannot be fetched is dropped from m.
func (s *Service) download(ctx context.Context, titleID int64, m *store.Metadata) error {
	type job struct {
		role, size string
		path       *string
	}
	jobs := []job{{Poster, posterSize, &m.Poster}, {Backdrop, backdropSize, &m.Backdrop}}
	for i := range m.Cast {
		jobs = append(jobs, job{Profile, profileSize, &m.Cast[i].Photo})
	}
	for i := range m.Episodes {
		jobs = append(jobs, job{Still, stillSize, &m.Episodes[i].Still})
	}
	dir := s.titleDir(titleID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	queue := make(chan job)
	var wg sync.WaitGroup
	for range maxConcurrent {
		wg.Go(func() {
			for j := range queue {
				if err := s.fetchImage(ctx, dir, j.role, j.size, *j.path); err != nil {
					if ctx.Err() == nil {
						s.log.Debug("image not downloaded", "path", *j.path, "error", err)
					}
					*j.path = ""
				}
			}
		})
	}
	for _, j := range jobs {
		if *j.path != "" {
			queue <- j
		}
	}
	close(queue)
	wg.Wait()
	return ctx.Err()
}

func (s *Service) fetchImage(ctx context.Context, dir, role, size, path string) error {
	file := filepath.Join(dir, imageName(role, path))
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	data, err := s.provider.Image(ctx, size, path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// tidy removes the image files a title no longer uses, or its whole
// directory when the title is gone.
func (s *Service) tidy(titleID int64) {
	dir := s.titleDir(titleID)
	t, err := s.store.Title(titleID)
	if errors.Is(err, store.ErrNotFound) {
		os.RemoveAll(dir)
		return
	}
	if err != nil {
		return
	}
	keep := map[string]bool{imageName(Poster, t.Poster): true, imageName(Backdrop, t.Backdrop): true}
	credits, err := s.store.Credits(titleID)
	if err != nil {
		return
	}
	for _, c := range credits {
		keep[imageName(Profile, c.Photo)] = true
	}
	eps, err := s.store.Episodes(titleID)
	if err != nil {
		return
	}
	for _, e := range eps {
		keep[imageName(Still, e.Still)] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	os.Remove(dir) // fails unless empty
}

// Forget removes the images of deleted titles.
func (s *Service) Forget(titleIDs ...int64) {
	for _, id := range titleIDs {
		os.RemoveAll(s.titleDir(id))
	}
}

// ForgetOthers removes the images of every title not in keep: those of
// titles deleted by a run that stopped before it could remove them.
func (s *Service) ForgetOthers(keep map[int64]bool) {
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || !e.IsDir() || keep[id] {
			continue
		}
		os.RemoveAll(filepath.Join(s.dir, e.Name()))
	}
}

func (s *Service) titleDir(id int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(id, 10))
}

// imageName is the file an image is kept in: its role and the provider's
// file name, so a changed image gets a new name.
func imageName(role, path string) string {
	return role + "-" + strings.TrimPrefix(path, "/")
}

// ImageFile returns the file holding one of a title's images. path is the
// provider path stored with the title, episode or cast member.
func (s *Service) ImageFile(titleID int64, role, path string) (string, error) {
	if !validImagePath(path) {
		return "", ErrNotFound
	}
	return filepath.Join(s.titleDir(titleID), imageName(role, path)), nil
}
