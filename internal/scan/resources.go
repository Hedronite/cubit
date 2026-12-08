package scan

import (
	"sort"

	"github.com/Hedronite/cubit/internal/memory"
	"github.com/Hedronite/cubit/internal/volume"
)

// buildResources reads the configured volumes and host memory once per scan.
// The order is total: resource_kind, then subject, then owner, so two scans of
// one machine give the same rows.
func buildResources(spec Spec, env Env) ([]Resource, *MemoryState) {
	out := make([]Resource, 0, len(spec.Volumes)+1)
	if len(spec.Volumes) > 0 {
		probes := make([]volume.Probe, 0, len(spec.Volumes))
		for _, v := range spec.Volumes {
			probes = append(probes, volume.Probe{Alias: v.Alias, Path: v.Path})
		}
		for _, u := range volume.Measure(probes, env.Statfs) {
			out = append(out, Resource{
				ResourceKind: "volume", Subject: u.Alias, Owner: u.Alias,
				Used: u.Used, Limit: u.Total, Reclaimable: 0,
				Observed: u.Observed, Warnings: u.Warnings, Available: u.Available,
			})
		}
	}
	if spec.Memory != nil && spec.Memory.Enabled {
		host := env.HostMemory
		if host == nil {
			host = memory.NewHostReader()
		}
		lister := env.Processes
		if lister == nil {
			lister = memory.NewProcessLister()
		}
		snap := memory.Collect(host, lister, spec.Memory.TopOwners, spec.Memory.OwnerMap)
		out = append(out, Resource{
			ResourceKind: "memory", Subject: "host", Owner: "host",
			Used: snap.Used, Limit: snap.Total, Reclaimable: 0,
			Observed: snap.Observed, Warnings: nonNilWarnings(snap.Warnings),
		})
		for _, owner := range snap.Owners {
			out = append(out, Resource{
				ResourceKind: "memory", Subject: owner.Owner, Owner: owner.Owner,
				Used: owner.Used, Limit: snap.Total, Reclaimable: 0,
				Observed: snap.Observed, Warnings: []string{},
			})
		}
		if spec.Memory.TopOwners > 0 {
			switch {
			case !snap.OwnersObserved:
				out = append(out, Resource{
					ResourceKind: "memory", Subject: "owners", Owner: "owners",
					Limit: snap.Total, Reclaimable: 0,
					Observed: false, Warnings: nonNilWarnings(snap.OwnerWarnings),
				})
			case len(snap.OwnerWarnings) > 0:
				var used int64
				for _, owner := range snap.Owners {
					used += owner.Used
				}
				out = append(out, Resource{
					ResourceKind: "memory", Subject: "owners", Owner: "owners",
					Used: used, Limit: snap.Total, Reclaimable: 0,
					Observed: true, Warnings: nonNilWarnings(snap.OwnerWarnings),
				})
			}
		}
		state := &MemoryState{
			Total: snap.Total, Used: snap.Used, Available: snap.Available,
			SwapTotal: snap.SwapTotal, SwapUsed: snap.SwapUsed,
			Compressed: snap.Compressed, CompressedKnown: snap.CompressedKnown,
			Pressure: snap.Pressure, Observed: snap.Observed,
			Owners: make([]MemoryOwner, 0, len(snap.Owners)),
		}
		for _, owner := range snap.Owners {
			state.Owners = append(state.Owners, MemoryOwner{Owner: owner.Owner, Used: owner.Used})
		}
		sort.SliceStable(state.Owners, func(i, j int) bool {
			if state.Owners[i].Used != state.Owners[j].Used {
				return state.Owners[i].Used > state.Owners[j].Used
			}
			return state.Owners[i].Owner < state.Owners[j].Owner
		})
		sort.SliceStable(out, func(i, j int) bool { return lessResource(out[i], out[j]) })
		return out, state
	}
	if len(out) == 0 {
		return nil, nil
	}
	sort.SliceStable(out, func(i, j int) bool { return lessResource(out[i], out[j]) })
	return out, nil
}

func lessResource(a, b Resource) bool {
	if a.ResourceKind != b.ResourceKind {
		return a.ResourceKind < b.ResourceKind
	}
	if a.Subject != b.Subject {
		return a.Subject < b.Subject
	}
	return a.Owner < b.Owner
}

func nonNilWarnings(w []string) []string {
	if w == nil {
		return []string{}
	}
	return w
}
