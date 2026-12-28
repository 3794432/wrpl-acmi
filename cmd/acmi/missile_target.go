package main

import (
	"math"
	"sort"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/projectiles"
)

const (
	seekerMaxTrackGapMS = 1000
	seekerMaxAirGapMS   = 1500
	seekerMaxErrorM     = 150
	seekerMinMarginM    = 200
	clearSeekerTarget   = "LockedTarget=0,WT_SeekerTargetSource="
)

// Compare in the game's local metre coordinates, before terrain projection.
// Only the 609-bit radar layout has been checked against aircraft tracks.
func seekerTargetAt(missile *track, state projectiles.SeekerState, t uint32, aircraft []*track) *track {
	if state.Kind != projectiles.SeekerKindRadar || state.Mode != projectiles.SeekerModeTrack ||
		state.BitLength != 609 || !state.HasTargetEstimate || state.TargetEstimate == [3]float32{} {
		return nil
	}
	est := state.TargetEstimate
	var best *track
	first, second := math.Inf(1), math.Inf(1)
	for _, tr := range aircraft {
		if tr == missile.parent || (missile.projectileSource != nil && missile.projectileSource.HasParent &&
			tr.key.id == missile.projectileSource.ParentUID) {
			continue
		}
		p, ok := seekerAircraftPosition(tr, t)
		if !ok {
			continue
		}
		dx, dy, dz := p[0]-float64(est[0]), p[1]-float64(est[1]), p[2]-float64(est[2])
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		if d < first {
			best, first, second = tr, d, first
		} else if d < second {
			second = d
		}
	}
	if first > seekerMaxErrorM || second <= first+seekerMinMarginM {
		return nil
	}
	return best
}

func seekerAircraftPosition(tr *track, t uint32) ([3]float64, bool) {
	s := tr.samples
	if len(s) < 2 || t < s[0].t || t >= s[len(s)-1].t || (tr.hasEnd && t >= tr.end) {
		return [3]float64{}, false
	}
	i := sort.Search(len(s), func(i int) bool { return s[i].t >= t })
	b := s[i]
	if b.t == t {
		return [3]float64{b.x, b.y, b.z}, true
	}
	a := s[i-1]
	if b.t-a.t > seekerMaxAirGapMS {
		return [3]float64{}, false
	}
	f := float64(t-a.t) / float64(b.t-a.t)
	return [3]float64{a.x + f*(b.x-a.x), a.y + f*(b.y-a.y), a.z + f*(b.z-a.z)}, true
}

// A pointer identifies one sortie even if the replay reuses a UID.
// Confirm on the second matching frame, without backdating a lock.
type seekerTargetLink struct {
	previous *track
	time     uint32
	linked   bool
}

func (l *seekerTargetLink) update(target *track, t uint32, ids map[trackKey]string) (string, uint32) {
	confirm := target != nil && target == l.previous && t > l.time && t-l.time <= seekerMaxTrackGapMS
	l.previous, l.time = target, t
	if !confirm {
		if l.linked {
			l.linked = false
			return clearSeekerTarget, 0
		}
		return "", 0
	}
	expiry := target.samples[len(target.samples)-1].t
	if target.hasEnd {
		expiry = min(expiry, target.end)
	}
	if expiry-t > seekerMaxTrackGapMS {
		expiry = t + seekerMaxTrackGapMS
	}
	if l.linked {
		return "", expiry
	}
	l.linked = true
	return "LockedTarget=" + ids[target.key] + ",WT_SeekerTargetSource=TrackEstimate", expiry
}
