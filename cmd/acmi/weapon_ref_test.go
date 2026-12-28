package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/groundmeta"
)

func TestWeaponRefActualMounts(t *testing.T) {
	table, err := loadMissileModels("embedded")
	if err != nil {
		t.Fatal(err)
	}
	named := &groundmeta.AircraftLoadout{Aircraft: "f_2a_adtw", Name: "f_2a_adtw_aim_7m"}
	custom := &groundmeta.AircraftLoadout{Aircraft: "f_2a_adtw", Name: "custom3", Slots: []groundmeta.LoadoutSlot{
		{Slot: 12, Preset: "aim_9m_slot12"}, {Slot: 1, Preset: "aim_9l_slot1"},
	}}
	flanker := &groundmeta.AircraftLoadout{Aircraft: "su_30mk2v_venezuela", Name: "su_30mk2v_venezuela_default"}
	mirage := &groundmeta.AircraftLoadout{Aircraft: "mirage_2000_5f", Name: "custom1", Slots: []groundmeta.LoadoutSlot{{Slot: 5, Preset: "pgm_2000_laser"}}}
	cases := []struct {
		load            *groundmeta.AircraftLoadout
		ref             uint32
		template, model string
		slot            int
	}{
		{named, 0x80002, "rocket", "AAM-3", 2},
		{named, 0x80003, "rocket", "AAM-3", 11},
		{named, 0x80004, "rocket", "AIM-7M", 3},
		{custom, 0x80000, "rocket", "AIM-9L", 1},
		{custom, 0x80001, "rocket", "AIM-9M", 12},
		{flanker, 0x80004, "rocket", "R-73E", 2},
		{mirage, 0x70000, "rocket", "PGM 2000/1", 5},
	}
	var tracks []*track
	for i, tt := range cases {
		tr := missileAssociationTestTrack(uint64(i+1), 17, 33, 42, tt.ref>>16, tt.template, 1)
		tr.projectileSource.WeaponRef = tt.ref
		tr.projectileSource.OwnerLoadout = tt.load
		tr.missileModel = &missileModelInfo{}
		tracks = append(tracks, tr)
	}
	if n := applyOwnerWeaponRefs(tracks, table); n != len(cases) {
		t.Errorf("resolved %d of %d", n, len(cases))
	}
	for i, tt := range cases {
		tr := tracks[i]
		info := tr.missileModel
		if tr.name != tt.model || info.Model != tt.model || info.MountSlot != tt.slot || info.Source != "OwnerWeaponRef" || info.Confidence != "high" || info.InternalName == "" {
			t.Errorf("ref %#x %s: %+v", tt.ref, tt.load.Name, info)
		}
	}
	props := strings.Join(missileModelProperties(tracks[0]), ",")
	for _, want := range []string{"WT_MissileModelSource=OwnerWeaponRef", "WT_MissileModelConfidence=high", "WT_WeaponSlot=2", "WT_WeaponRef=524290"} {
		if !strings.Contains(props, want) {
			t.Error(props)
		}
	}
}

func TestWeaponRefRejectsIncompleteOrConflictingEvidence(t *testing.T) {
	table, err := loadMissileModels("embedded")
	if err != nil {
		t.Fatal(err)
	}
	makeTrack := func() *track {
		tr := missileAssociationTestTrack(2, 17, 33, 42, 8, "rocket", 1)
		tr.projectileSource.OwnerLoadout = &groundmeta.AircraftLoadout{Aircraft: "f_2a_adtw", Name: "custom0", Slots: []groundmeta.LoadoutSlot{{Slot: 1, Preset: "jp_aam3_default"}}}
		tr.missileModel = &missileModelInfo{}
		return tr
	}
	for _, change := range []func(*track){
		func(tr *track) { tr.projectileSource.OwnerLoadout = nil },
		func(tr *track) { tr.projectileSource.OwnerEID = 0 },
		func(tr *track) { tr.projectileSource.WeaponRef = 0x8ffff },
		func(tr *track) {
			tr.projectileSource.OwnerLoadout.Slots = append(tr.projectileSource.OwnerLoadout.Slots, groundmeta.LoadoutSlot{Slot: 7, Preset: "missing"})
		},
		func(tr *track) {
			tr.projectileSource.OwnerLoadout.Slots = append(tr.projectileSource.OwnerLoadout.Slots, tr.projectileSource.OwnerLoadout.Slots[0])
		},
		func(tr *track) { tr.missileModel.Model = "AIM-9M"; tr.missileModel.Source = "KillReportMatched" },
		func(tr *track) { tr.missileModel.ModelConflict = "existing conflict" },
		func(tr *track) { tr.surfaceLaunch = &surfaceMissileLaunch{} },
		func(tr *track) { missileAssociationAttachSeeker(tr, missileAssociationRadarMotion()) },
	} {
		tr := makeTrack()
		change(tr)
		before := *tr.missileModel
		if n := applyOwnerWeaponRefs([]*track{tr}, table); n != 0 || tr.missileModel.Source != before.Source || tr.missileModel.Model != before.Model {
			t.Errorf("overwrote evidence: %+v", tr.missileModel)
		}
	}
	for _, override := range []*missileModelTable{nil, {Aliases: table.Aliases}} {
		if applyOwnerWeaponRefs([]*track{makeTrack()}, override) != 0 {
			t.Error("ignored model table override")
		}
	}
}

func TestWeaponRefOrderAndTriggerIsolation(t *testing.T) {
	p := weaponRefProfile{Slots: map[int]map[string][]weaponStation{
		1: {"pair": {{Order: 4, Trigger: 8, Key: "A"}, {Order: 4, Trigger: 8, Key: "B"}, {Order: 1, Trigger: 7, Key: "C"}}},
		2: {"unresolved": {{Order: 1, Trigger: 8}}},
	}}
	load := &groundmeta.AircraftLoadout{Name: "custom0", Slots: []groundmeta.LoadoutSlot{{Slot: 1, Preset: "pair"}, {Slot: 2, Preset: "unresolved"}}}
	w := p.resolve(load)
	for ref, want := range map[uint32]string{0x80000: "", 0x80001: "A", 0x80002: "B", 0x70000: "C"} {
		got, ok := w.lookup(ref)
		if ok != (want != "") || got.Key != want {
			t.Errorf("%x: %+v", ref, got)
		}
	}
	w[8][0].Order = -1
	if _, ok := w.lookup(0x80001); ok {
		t.Error("unverified ordering changed the index")
	}
}

func TestWeaponRefCatalogRevision(t *testing.T) {
	var catalog weaponRefCatalog
	if err := json.Unmarshal(weaponRefData, &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.Schema != 1 || catalog.Commit != missileCarriers.Commit || len(catalog.Aircraft) == 0 {
		t.Fatal("catalog revision mismatch")
	}
	for key, raw := range catalog.Aircraft {
		var profile weaponRefProfile
		if err := json.Unmarshal(raw, &profile); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
}
