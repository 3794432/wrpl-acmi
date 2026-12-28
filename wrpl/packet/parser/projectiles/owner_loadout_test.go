package projectiles

import (
	"testing"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/danet"
	ecs2 "github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/ecs2"
	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/groundmeta"
)

func spawnLoadout(name string) *groundmeta.AircraftLoadout {
	return &groundmeta.AircraftLoadout{
		Aircraft: "f_16c_block_50",
		Name:     name,
		Slots:    make([]groundmeta.LoadoutSlot, 1),
	}
}

func TestMissileOwnerLoadoutSnapshotSelection(t *testing.T) {
	p := NewMetadataParser(spawnTestMaps(), true)
	const owner = uint64(321)
	loadout := spawnLoadout("custom0")
	p.ownerLoadouts[owner] = loadout
	for _, trigger := range []uint32{7, 8} {
		r := danet.NewBitReader(spawnRocketValue(owner, 0, trigger<<16, 1, 2, 3))
		s := p.readProjectileConstruction(600+uint64(trigger), r, 100, "rocket", nil, projectileKindRocket)
		if s == nil || s.OwnerLoadout != loadout {
			t.Fatalf("trigger %d did not retain the exact owner loadout: %+v", trigger, s)
		}
	}

	// Other launch kinds and other owners do not consume or inherit it.
	for _, ref := range []uint32{3 << 16, 14 << 16} {
		r := danet.NewBitReader(spawnRocketValue(owner, 0, ref, 1, 2, 3))
		if s := p.readProjectileConstruction(700+uint64(ref>>16), r, 200, "rocket", nil, projectileKindRocket); s == nil || s.OwnerLoadout != nil {
			t.Fatalf("trigger %d inherited a loadout: %+v", ref>>16, s)
		}
	}
	r := danet.NewBitReader(spawnRocketValue(owner, 0, 9<<16, 1, 2, 3))
	if s := p.readProjectileConstruction(720, r, 200, "bomb", nil, projectileKindBomb); s == nil || s.OwnerLoadout != nil {
		t.Fatalf("bomb inherited a loadout: %+v", s)
	}
	r = danet.NewBitReader(spawnRocketValue(owner+1, 0, 8<<16, 1, 2, 3))
	if s := p.readProjectileConstruction(721, r, 200, "rocket", nil, projectileKindRocket); s == nil || s.OwnerLoadout != nil {
		t.Fatalf("another owner inherited the loadout: %+v", s)
	}
}

func TestOwnerLoadoutReplacementAndDestructionIsolation(t *testing.T) {
	p := NewMetadataParser(spawnTestMaps(), true)
	const owner = uint64(321)
	first := spawnLoadout("custom0")
	p.ownerLoadouts[owner] = first
	r := danet.NewBitReader(spawnRocketValue(owner, 0, 8<<16, 1, 2, 3))
	before := p.readProjectileConstruction(801, r, 100, "rocket", nil, projectileKindRocket)
	if before == nil || before.OwnerLoadout != first {
		t.Fatalf("missing initial snapshot: %+v", before)
	}

	// A new construction for the same EID replaces only the map entry.
	second := spawnLoadout("custom1")
	p.ownerLoadouts[owner] = second
	r = danet.NewBitReader(spawnRocketValue(owner, 0, 7<<16, 1, 2, 3))
	after := p.readProjectileConstruction(802, r, 200, "rocket", nil, projectileKindRocket)
	if after == nil || after.OwnerLoadout != second {
		t.Fatalf("replacement loadout not observed: %+v", after)
	}
	if before.OwnerLoadout != first || before.OwnerLoadout.Name != "custom0" {
		t.Fatal("replacement mutated the earlier release snapshot")
	}

	// Destruction drops the owner entry and keeps earlier snapshots.
	if err := p.parseDestruction(spawnDestructionPacket(owner), 300); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.ownerLoadouts[owner]; ok {
		t.Fatal("destroyed owner retained its loadout")
	}
	r = danet.NewBitReader(spawnRocketValue(owner, 0, 8<<16, 1, 2, 3))
	if later := p.readProjectileConstruction(803, r, 400, "rocket", nil, projectileKindRocket); later == nil || later.OwnerLoadout != nil {
		t.Fatalf("destroyed owner supplied a later release: %+v", later)
	}
	if before.OwnerLoadout.Name != "custom0" || after.OwnerLoadout.Name != "custom1" {
		t.Fatal("destruction erased earlier release snapshots")
	}

	// Any reconstruction of the EID starts without the prior loadout.
	p.ownerLoadouts[owner] = first
	p.parseConstruction(owner, nil, 500)
	if _, ok := p.ownerLoadouts[owner]; ok {
		t.Fatal("reconstructed owner inherited its prior loadout")
	}
}

func TestOwnerStorageLoadoutFailureKeepsOriginalPath(t *testing.T) {
	const (
		storageData ecs2.DataComponentHash = 0x55555555
		storageType ecs2.ComponentHash     = 0x66666666
		owner                              = uint64(777)
	)
	// Field 0x33 with an empty weapons stream; loadout decoding reads other
	// fields, so this drives both decoders without knowing loadout contents.
	weaponsRaw := []byte{9, 0, 0x01, 0x70, 0x18, 0, 0, 0, 0x66, 0x80}
	for _, test := range []struct {
		name  string
		raw   []byte
		armed bool
	}{
		{"weapons fields only", weaponsRaw, true},
		{"malformed storage", []byte{1, 2, 3}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			maps := spawnTestMaps()
			maps.ComponentNames[uint32(storageType)] = "UnitStorage"
			maps.DataComponents[uint32(storageData)] = ecs2.DataComponentDef{Name: "unit_storage__aircraft", ComponentHash: uint32(storageType)}
			maps.DataComponentParsers[storageData] = ecs2.ComponentParserFunc(func(r *danet.BitReader, ctx *ecs2.PacketECSParser) (any, error) {
				return ecs2.UnitStorage{Raw: test.raw}, nil
			})
			p := NewMetadataParser(maps, true)
			block := spawnTemplateBlock(50, "unit", []spawnWireComponent{
				{id: 200, dataHash: storageData, typeHash: storageType},
				{id: 201, dataHash: testUIDData, typeHash: testUIDType},
			}, true, []spawnWireValue{
				{local: 0},
				{local: 1, data: spawnU32(777)},
			})
			p.parseConstruction(owner, block, 100)
			if uid, ok := p.ownerUIDs[owner]; !ok || uid != 777 {
				t.Fatalf("storage decode interrupted later components: uid=%v ok=%v", uid, ok)
			}
			if _, ok := p.ownerWeapons[owner]; ok != test.armed {
				t.Fatalf("weapons captured=%v, want %v", ok, test.armed)
			}
		})
	}
}
