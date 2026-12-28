package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl"
	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/projectiles"
)

func seekerTestPlane(id uint64, x float64) *track {
	return &track{key: trackKey{air: true, id: id}, samples: []acmiSample{
		{t: 1000, x: x - 300}, {t: 2000, x: x + 300}, {t: 3000, x: x + 900},
	}}
}

func TestSeekerTargetGeometry(t *testing.T) {
	m := seekerACMITestARH()
	m.projectileSource = &projectiles.Projectile{ParentUID: 12, HasParent: true}
	state := projectiles.SeekerState{Kind: projectiles.SeekerKindRadar, Mode: projectiles.SeekerModeTrack,
		BitLength: 609, HasTargetEstimate: true, TargetEstimate: [3]float32{1000, 0, 0}}
	target, other, owner := seekerTestPlane(7, 1150), seekerTestPlane(8, 1351), seekerTestPlane(12, 1000)
	check := func(want *track) {
		t.Helper()
		if got := seekerTargetAt(m, state, 1500, []*track{owner, other, target}); got != want {
			t.Fatalf("got %p want %p", got, want)
		}
	}
	check(target) // interpolated, owner closer but excluded
	other = seekerTestPlane(8, 1350)
	check(nil) // exactly 200 m margin is ambiguous
	other = seekerTestPlane(8, 2000)
	target = seekerTestPlane(7, 1151)
	check(nil)
	target = seekerTestPlane(7, 1000)
	target.samples = []acmiSample{{t: 1000, x: 1000}, {t: 2501, x: 1000}}
	check(nil)
	target = seekerTestPlane(7, 1000)
	target.hasEnd, target.end = true, 1500
	check(nil)
	target.hasEnd = false
	state.Mode = projectiles.SeekerModeSearch
	check(nil)
	state.Mode, state.BitLength = projectiles.SeekerModeTrack, 607
	check(nil)
	state.BitLength, state.HasTargetEstimate = 609, false
	check(nil)
}

func TestSeekerTargetRequiresContinuousSortie(t *testing.T) {
	a, b := seekerTestPlane(7, 1000), seekerTestPlane(7, 1000)
	b.key.sortie = 1
	ids := map[trackKey]string{a.key: "A", b.key: "10"}
	var link seekerTargetLink
	for _, step := range []struct {
		target *track
		at     uint32
		want   string
	}{
		{a, 1000, ""}, {a, 1000, ""}, {a, 1050, "LockedTarget=A,WT_SeekerTargetSource=TrackEstimate"},
		{a, 1100, ""}, {b, 1200, clearSeekerTarget}, {b, 1300, "LockedTarget=10,WT_SeekerTargetSource=TrackEstimate"},
		{nil, 1400, clearSeekerTarget}, {a, 1500, ""}, {a, 2501, ""},
	} {
		if got, _ := link.update(step.target, step.at, ids); got != step.want {
			t.Fatalf("at %d: got %q want %q", step.at, got, step.want)
		}
	}
}

func TestWriterSeekerTargetLinkAndExpiry(t *testing.T) {
	sample := func(at uint32, mode uint64) acmiSample {
		raw := seekerACMITestBits(609)
		raw[0] = 3
		seekerACMITestPutMSB(raw, 8, 3, mode)
		seekerACMITestPutLE(raw, 12, 32, uint64(math.Float32bits(1000)))
		s := seekerACMITestSample(&projectiles.RawMotion{Complete: true, HasTail: true,
			HasSeekerBlock: true, SeekerBitLength: 609, SeekerRawBits: raw})
		s.t = at
		return s
	}
	m := seekerACMITestARH()
	m.hasEnd, m.end = true, 3500
	m.samples = []acmiSample{sample(1000, 7), sample(1100, 7), sample(1200, 1), sample(1300, 7), sample(1400, 7)}
	a := seekerTestPlane(27, 1000)
	for i := range a.samples {
		a.samples[i].x = 1000
	}
	render := func(off bool) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "links.acmi")
		ctx := acmiWriterContext{recordingTime: time.Unix(0, 0), suppressSeekerProperties: off}
		if err := writeACMIWithContext(path, wrpl.WRPLHeader{}, []*track{a, m}, nil, nil, nil, "", acmiSourceContext{}, ctx); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	got := render(false)
	if strings.Count(got, "LockedTarget=1,WT_SeekerTargetSource=TrackEstimate") != 2 ||
		strings.Count(got, clearSeekerTarget) != 2 || !strings.Contains(got, "#1.400\n2,"+clearSeekerTarget) {
		t.Fatal("expected two confirmed links, a search clear, and an independent timeout")
	}
	a.hasEnd, a.end = true, 1700
	_, tail, found := strings.Cut(render(false), "#0.700\n")
	frame, _, _ := strings.Cut(tail, "\n#")
	if !found || !strings.Contains(frame, "2,"+clearSeekerTarget) {
		t.Fatalf("missing clear at target destruction: %q", frame)
	}
	if off := render(true); strings.Contains(off, "LockedTarget=") || strings.Contains(off, "WT_SeekerTargetSource=") {
		t.Fatal("link survived seeker suppression")
	}
}
