package packetfm

import (
	"testing"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/danet"
	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet"
)

func sensorTestBits(values ...int) []byte {
	bits := make([]bool, 0, 64)
	add := func(value, count int) {
		for bit := count - 1; bit >= 0; bit-- {
			bits = append(bits, value&(1<<bit) != 0)
		}
	}
	if len(values)%2 != 0 {
		panic("sensorTestBits expects value/count pairs")
	}
	for i := 0; i < len(values); i += 2 {
		add(values[i], values[i+1])
	}
	out := make([]byte, (len(bits)+7)/8)
	for i, bit := range bits {
		if bit {
			out[i/8] |= 1 << (7 - i%8)
		}
	}
	return out
}

func TestSensorPreservesExistingKindOneWireLayout(t *testing.T) {
	// The existing runtime layout still reads the kind-1 has-state bit after
	// the leading state and kind/slot byte. The newer documentation does not
	// justify changing that alignment for older replays.
	r := danet.NewBitReader(sensorTestBits(0, 1, 0x12, 8, 0, 1, 0, 7))
	sensor, err := readSensor(r)
	if err != nil {
		t.Fatal(err)
	}
	if sensor.FirstBool || sensor.SensorKind() != 1 || sensor.SensorSlot() != 2 || sensor.Data1 == nil || sensor.Data1.HasState() {
		t.Fatalf("off sensor = %+v", sensor)
	}
	if r.BitOffset != 10 {
		t.Fatalf("off record consumed %d bits, want preserved 10-bit layout", r.BitOffset)
	}
}

func TestSensorKindOneNamedFields(t *testing.T) {
	packed := uint16(5 | (42 << 4) | (9 << 10))
	transceiver, pattern, signal := RadarModeIndices(packed)
	if transceiver != 5 || pattern != 42 || signal != 9 {
		t.Fatalf("packed indices = %d/%d/%d", transceiver, pattern, signal)
	}
	data := &FMSensorType1Data{Unk0: true, Unk1: packed, Unk2: 12.5, Unk3: 999, Unk4: 123, Unk5: 456}
	if !data.HasState() || data.PackedIndices() != packed || data.ModeChangeTime() != 12.5 || data.AzimuthRaw() != 123 || data.ElevationRaw() != 456 {
		t.Fatalf("kind-1 accessors = %+v", data)
	}
	sensor := FMSensorData{FirstBool: true, SensorType: 0x2a}
	if sensor.SensorKind() != 2 || sensor.SensorSlot() != 10 {
		t.Fatalf("sensor kind/slot = %d/%d", sensor.SensorKind(), sensor.SensorSlot())
	}
}

func TestTargetListDistinguishesExplicitEmptyFromUnavailable(t *testing.T) {
	empty, err := readTargets(danet.NewBitReader([]byte{0}), false)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("explicit empty designation list = %v/%v; want non-nil empty", empty, err)
	}
	for _, wire := range [][]byte{nil, {0x10}, {0x90}} {
		partial, err := readTargets(danet.NewBitReader(wire), false)
		if err == nil || partial != nil {
			t.Fatalf("unavailable/truncated designation list %x = %v/%v; want nil/error", wire, partial, err)
		}
	}
}

// targetWireBuilder packs fields MSB-first into bytes, matching danet.BitReader.
type targetWireBuilder struct{ bits []bool }

func (b *targetWireBuilder) add(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		b.bits = append(b.bits, v&(1<<uint(i)) != 0)
	}
}
func (b *targetWireBuilder) bytes() []byte {
	out := make([]byte, (len(b.bits)+7)/8)
	for i, bit := range b.bits {
		if bit {
			out[i/8] |= 1 << (7 - i%8)
		}
	}
	return out
}

// minimalTargetWire builds a target designation record with every optional
// field absent, optionally followed by the 0x00018C37 extra tail (presence bit
// plus a compressed value).
func minimalTargetWire(extraTail bool, tailValue uint32) []byte {
	b := &targetWireBuilder{}
	b.add(0, 8)  // Unk0
	b.add(0, 8)  // Unk1
	b.add(0, 1)  // Unk2: no Unk3
	b.add(0, 1)  // Unk4: else branch
	b.add(0, 96) // Unk7 [3]float32
	b.add(0, 96) // Unk8 [3]float32
	b.add(0, 32) // Unk9
	b.add(0, 1)  // Unk10
	b.add(0, 1)  // Unk11
	b.add(0, 1)  // Unk12: no Unk13
	b.add(0, 1)  // Unk14
	b.add(0, 1)  // Unk15: no Unk17
	b.add(0, 1)  // Unk16
	b.add(0, 1)  // Unk18: no Unk19
	if extraTail {
		b.add(1, 1) // extra tail present
		// compressed varint, little-endian 7-bit groups, continuation bit 0x80
		v := tailValue
		for {
			group := v & 0x7f
			v >>= 7
			if v != 0 {
				group |= 0x80
			}
			b.add(group, 8)
			if v == 0 {
				break
			}
		}
	}
	return b.bytes()
}

func TestTargetExtraTailConsumedOnlyWhenEnabled(t *testing.T) {
	// The minimal record fields sum to 249 bits; the wire is byte-padded.
	const legacyBits = 249
	// tail value 300 encodes as two varint bytes: 1 presence bit + 16 bits.
	const extendedBits = legacyBits + 1 + 16

	// Without the tail field the record ends after Unk18; the parser must stop
	// there and leave the padding untouched.
	wire := minimalTargetWire(false, 0)
	r := danet.NewBitReader(wire)
	if _, err := readTarget(r, false); err != nil {
		t.Fatal(err)
	}
	if r.BitOffset != legacyBits {
		t.Fatalf("legacy record consumed %d bits, want %d", r.BitOffset, legacyBits)
	}

	// With the tail enabled the presence bit and compressed value are read.
	tail := minimalTargetWire(true, 300)
	r = danet.NewBitReader(tail)
	if _, err := readTarget(r, true); err != nil {
		t.Fatal(err)
	}
	if r.BitOffset != extendedBits {
		t.Fatalf("extended record consumed %d bits, want %d", r.BitOffset, extendedBits)
	}

	// The same extended wire read with the tail disabled must stop before the
	// tail, proving the field is gated rather than always present.
	r = danet.NewBitReader(tail)
	if _, err := readTarget(r, false); err != nil {
		t.Fatal(err)
	}
	if r.BitOffset != legacyBits {
		t.Fatalf("disabled tail consumed %d bits, want %d", r.BitOffset, legacyBits)
	}
}

// minimalFMWire builds a one-aircraft flight-model sync whose single entry has
// no weapons, engines, sensors, countermeasures or targets, optionally inserting
// the 0x00018C37 engine pre-field (presence bit plus uint16) before the engine
// count. The entry is followed by the 0x7FF end marker.
func minimalFMWire(enginePreField bool, preValue uint16) []byte {
	b := &targetWireBuilder{}
	b.add(1, 1)  // hasUID
	b.add(1, 8)  // uid = 1 (compressed, single byte)
	b.add(0, 1)  // noData = false
	b.add(0, 1)  // unk0
	b.add(0, 1)  // unk1
	b.add(0, 1)  // unk2
	b.add(0, 32) // unk3
	b.add(0, 1)  // unk4
	b.add(0, 1)  // unk5 absent
	b.add(0, 8)  // unk10 = 0 weapons (zigzag 0)
	b.add(0, 96) // position [3]float32
	b.add(0, 32) // euler
	b.add(0, 32) // unk12
	// align to byte boundary: current bit count is 1+8+1+1+1+1+32+1+1+8+96+32+32 = 283
	for len(b.bits)%8 != 0 {
		b.bits = append(b.bits, false)
	}
	b.add(0, 56) // unk13 [7]byte
	if enginePreField {
		b.add(1, 1) // engine pre-field present
		b.add(uint32(preValue), 16)
	}
	b.add(0, 8) // enginesNum = 0
	b.add(0, 8) // sensorsCount = 0
	b.add(0, 8) // counterMeasuresCount = 0
	b.add(0, 4) // targetsNum = 0
	b.add(0, 1) // unk14
	b.add(0, 1) // unk17
	// end marker
	b.add(1, 1) // hasUID
	// uid 0x7ff compressed = 0xFF 0x0F
	b.add(0xFF, 8)
	b.add(0x0F, 8)
	return b.bytes()
}

func TestEnginePreFieldConsumedOnlyWhenEnabled(t *testing.T) {
	wire := minimalFMWire(true, 0x1234)
	pk := &packet.Packet{PacketType: 2, PacketPayload: wire}

	p := &PacketFlightModelParser{EnginePreField: true}
	res, err := p.Parse2(pk)
	if err != nil {
		t.Fatalf("extended parse: %v", err)
	}
	if len(res.Entries) != 1 || res.Entries[0].Data == nil || len(res.Entries[0].Data.EnginesData) != 0 {
		t.Fatalf("extended entries = %+v", res.Entries)
	}

	// With the pre-field disabled the same wire misreads the engine count, so
	// the parse must fail rather than silently accept the legacy layout.
	p = &PacketFlightModelParser{EnginePreField: false}
	if _, err := p.Parse2(pk); err == nil {
		t.Fatal("legacy parse of extended wire succeeded; want failure")
	}

	// A legacy wire (no pre-field) still parses with the flag disabled.
	legacy := minimalFMWire(false, 0)
	p = &PacketFlightModelParser{EnginePreField: false}
	res, err = p.Parse2(&packet.Packet{PacketType: 2, PacketPayload: legacy})
	if err != nil || len(res.Entries) != 1 {
		t.Fatalf("legacy parse: entries=%d err=%v", len(res.Entries), err)
	}
}
