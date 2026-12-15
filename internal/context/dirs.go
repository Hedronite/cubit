package context

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"

	"github.com/Hedronite/cubit/internal/contain"
	"github.com/Hedronite/cubit/internal/walk"
)

type inode struct{ dev, ino uint64 }

type dirMeter struct {
	opts       Options
	budget     *walk.Budget
	comps      []string
	seen       map[inode]struct{}
	depthGuard int
	bytes      int64
	partial    bool
	truncated  bool
}

func unobservableDir(u DirUsage) DirUsage {
	u.Used = 0
	u.Observed = false
	u.Warnings = []string{"unobservable"}
	return u
}

// measureDir walks one declared directory stat-only. The configured directory
// itself is resolved once through contain.OpenRoot (the operator named it);
// every entry below it is lstat'd and only real directories are opened through
// contain.ChildWith, down to the depth guard. Symlinks are counted by their own
// lstat blocks and never followed; regular files are never opened. A cancelled
// ctx stops the walk and returns the bytes counted so far with truncated.
func measureDir(ctx context.Context, spec DirSpec, opts Options) DirUsage {
	u := DirUsage{Alias: spec.Alias, Limit: spec.LimitBytes}
	if ctx.Err() != nil {
		u.Observed = true
		u.Warnings = []string{"truncated"}
		return u
	}
	root, real, err := contain.OpenRoot(spec.Path, opts.refuser())
	if err != nil {
		return unobservableDir(u)
	}
	defer root.Close()
	fi, err := root.Stat(".")
	if err != nil || !fi.IsDir() {
		return unobservableDir(u)
	}
	own, ok := opts.stat(fi)
	if !ok {
		return unobservableDir(u)
	}
	now := opts.now()
	start := now()
	budget := walk.NewBudgetAt(start, spec.MaxFiles, spec.MaxDuration, now)
	m := &dirMeter{
		opts:       opts,
		budget:     budget,
		comps:      contain.Components(real),
		seen:       map[inode]struct{}{},
		depthGuard: opts.depthGuard(),
	}
	if err := m.walk(ctx, root, own, 0, true); err != nil {
		return unobservableDir(u)
	}
	if m.budget.DeadlineExceeded() || m.budget.FilesExceeded() {
		m.truncated = true
	}
	if m.partial {
		u.Warnings = append(u.Warnings, "partial")
	}
	if m.truncated {
		u.Warnings = append(u.Warnings, "truncated")
	}
	if u.Warnings == nil {
		u.Warnings = []string{}
	}
	u.Used = m.bytes
	u.Observed = true
	return u
}

func (m *dirMeter) add(st walk.Stat) {
	m.bytes += int64(st.Blocks) * 512 //nolint:gosec // blocks come from stat, far below 2^53
}

// walk lists one already-open directory (directory open only), adds its own
// blocks, and visits every entry by lstat. A top-level listing failure is
// returned so the caller reports unobservable; a failure below the top is
// partial. Directories at or below the depth guard are counted by their own
// lstat blocks but never opened, and a cancelled ctx stops the walk as
// truncated.
func (m *dirMeter) walk(ctx context.Context, dir *os.Root, own walk.Stat, depth int, top bool) error {
	if ctx.Err() != nil {
		m.truncated = true
		return nil
	}
	f, err := dir.Open(".")
	if err != nil {
		if top {
			return err
		}
		m.partial = true
		return nil
	}
	var names []string
	cut := false
	for {
		if ctx.Err() != nil {
			_ = f.Close()
			m.truncated = true
			return nil
		}
		chunk, rerr := f.Readdirnames(256)
		if len(chunk) > 0 {
			names = append(names, chunk...)
			if !m.budget.Entries(len(chunk)) {
				cut = true
				break
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			m.partial = true
			break
		}
	}
	_ = f.Close()
	if cut {
		m.truncated = true
		return nil
	}
	if ctx.Err() != nil {
		m.truncated = true
		return nil
	}
	sort.Strings(names)
	m.add(own)
	for _, name := range names {
		if ctx.Err() != nil {
			m.truncated = true
			return nil
		}
		if !m.budget.Alive() {
			m.truncated = true
			return nil
		}
		m.comps = append(m.comps, name)
		if m.opts.refuser().Refused(m.comps) {
			m.partial = true
			m.comps = m.comps[:len(m.comps)-1]
			continue
		}
		fi, err := dir.Lstat(name)
		if err != nil {
			m.partial = true
			m.comps = m.comps[:len(m.comps)-1]
			continue
		}
		st, ok := m.opts.stat(fi)
		if !ok {
			m.partial = true
			m.comps = m.comps[:len(m.comps)-1]
			continue
		}
		if fi.IsDir() {
			childDepth := depth + 1
			if childDepth >= m.depthGuard {
				m.add(st)
				m.partial = true
				m.comps = m.comps[:len(m.comps)-1]
				continue
			}
			child, cerr := contain.ChildWith(dir, name, fi)
			if cerr != nil {
				m.partial = true
				m.comps = m.comps[:len(m.comps)-1]
				continue
			}
			werr := m.walk(ctx, child, st, childDepth, false)
			_ = child.Close()
			if werr != nil {
				m.partial = true
			}
			m.comps = m.comps[:len(m.comps)-1]
			continue
		}
		if st.Nlink > 1 {
			k := inode{st.Dev, st.Ino}
			if _, dup := m.seen[k]; dup {
				m.comps = m.comps[:len(m.comps)-1]
				continue
			}
			m.seen[k] = struct{}{}
		}
		m.add(st)
		m.comps = m.comps[:len(m.comps)-1]
	}
	return nil
}
