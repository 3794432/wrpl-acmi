package main

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/groundmeta"
	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/projectiles"
)

//go:embed data/weapon_refs.json
var weaponRefData []byte

type weaponRefCatalog struct {
	Schema   int
	Commit   string
	Bombs    map[string]string
	Aircraft map[string]json.RawMessage
}

type weaponRefProfile struct {
	Slots map[int]map[string][]weaponStation
	Named map[string][]groundmeta.LoadoutSlot
}

type weaponStation struct {
	Order   int
	Trigger uint32
	Key     string
	Slot    int
}

type mountedWeapons map[uint32][]weaponStation

// The index is per trigger, not a station number or a count of individual
// rounds. Preserve BLK order for equal priorities, including multiple launchers
// at one station. Dropping an unknown station would shift all later indices.
func (p *weaponRefProfile) resolve(load *groundmeta.AircraftLoadout) mountedWeapons {
	selected := p.Named[load.Name]
	if strings.HasPrefix(load.Name, "custom") {
		selected = load.Slots
	}
	if len(selected) == 0 {
		return nil
	}
	result := make(mountedWeapons)
	seen := make(map[int]bool, len(selected))
	for _, choice := range selected {
		stores, ok := p.Slots[choice.Slot][choice.Preset]
		if !ok || seen[choice.Slot] {
			return nil
		}
		seen[choice.Slot] = true
		for _, store := range stores {
			store.Slot = choice.Slot
			result[store.Trigger] = append(result[store.Trigger], store)
		}
	}
	for _, group := range result {
		sort.SliceStable(group, func(i, j int) bool { return group[i].Order < group[j].Order })
	}
	return result
}

func (weapons mountedWeapons) lookup(ref uint32) (weaponStation, bool) {
	group := weapons[ref>>16]
	index := int(ref & 0xffff)
	if index >= len(group) || group[index].Key == "" {
		return weaponStation{}, false
	}
	selected := group[index]
	// Without explicit ordering the reference is useful only when the
	// ordering cannot change the selected weapon identity.
	if len(group) > 1 && group[0].Order < 0 {
		for _, other := range group {
			if other.Key != selected.Key {
				return weaponStation{}, false
			}
		}
	}
	return selected, true
}

// Resolve after direct reports, replay-specific overrides and existing exact
// owner associations. Do not feed these identities back into propagation.
func applyOwnerWeaponRefs(tracks []*track, table *missileModelTable) int {
	if table == nil || !table.embedded {
		return 0
	}
	var catalog weaponRefCatalog
	if err := json.Unmarshal(weaponRefData, &catalog); err != nil || catalog.Schema != 1 || catalog.Commit != missileCarriers.Commit {
		return 0
	}
	profiles := make(map[string]*weaponRefProfile)
	snapshots := make(map[*groundmeta.AircraftLoadout]mountedWeapons)
	count := 0
	for _, tr := range tracks {
		if tr == nil || !tr.key.missile || tr.surfaceLaunch != nil || tr.projectileSource == nil {
			continue
		}
		info, src := tr.missileModel, tr.projectileSource
		load := src.OwnerLoadout
		if load == nil || src.OwnerEID == 0 || info == nil || info.Model != "" || info.ModelConflict != "" {
			continue
		}
		group, seen := snapshots[load]
		if !seen {
			key := strings.ToLower(load.Aircraft)
			p, known := profiles[key]
			if !known {
				if raw := catalog.Aircraft[key]; raw != nil {
					var profile weaponRefProfile
					if json.Unmarshal(raw, &profile) == nil {
						p = &profile
					}
				}
				profiles[key] = p
			}
			if p != nil {
				group = p.resolve(load)
			}
			snapshots[load] = group
		}
		station, ok := group.lookup(src.WeaponRef)
		if !ok {
			continue
		}
		entry, ok := table.Aliases[station.Key]
		if !ok && station.Trigger == missileNameArmamentTriggerAGM {
			if label := catalog.Bombs[station.Key]; label != "" {
				entry = missileModelAliasEntry{Role: "AGM", Model: label, InternalName: station.Key, Confidence: "high"}
			}
		}
		if entry.Model == "" || (entry.Confidence != "confirmed" && entry.Confidence != "high") {
			continue
		}
		if !weaponRefCompatible(tr, station.Trigger, entry) {
			continue
		}
		info.Model, info.InternalName = entry.Model, entry.InternalName
		info.Source, info.Confidence = "OwnerWeaponRef", "high"
		info.ModelTableApplied = true
		info.ModelCandidates = nil
		info.MountSlot = station.Slot
		tr.name = entry.Model
		count++
	}
	return count
}

func weaponRefCompatible(tr *track, trigger uint32, entry missileModelAliasEntry) bool {
	if trigger != missileNameArmamentTriggerAAM && trigger != missileNameArmamentTriggerAGM {
		return false
	}
	if (trigger == missileNameArmamentTriggerAGM) != (entry.Role == "AGM") {
		return false
	}
	kind, conflict := missileAssociationSeekerKind(tr)
	if conflict {
		return false
	}
	guidance := missileAssociationAliasGuidance(entry)
	if guidance != "" && kind != projectiles.SeekerKindUnknown && !missileAssociationSeekerAllows(guidance, kind) {
		return false
	}
	if trigger == missileNameArmamentTriggerAAM {
		template, ok := missileAssociationTemplate(tr.projectileSource.Template)
		if !ok || !missileAssociationCandidateAllowed(missileAssociationCandidate{guidance: guidance}, trigger, template) {
			return false
		}
		if entry.IRNavigation != "" {
			if nav := inferredIRNavigation(tr); nav != "" && nav != entry.IRNavigation {
				return false
			}
		}
	}
	return true
}
