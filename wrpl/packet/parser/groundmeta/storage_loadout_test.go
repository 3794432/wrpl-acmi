package groundmeta

import (
	"encoding/binary"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type addedLoadoutField struct {
	id   uint16
	data []byte
	bits int
}

func addedLoadoutFieldBytes(id uint16, data []byte) addedLoadoutField {
	return addedLoadoutField{id: id, data: data, bits: len(data) * 8}
}

func addedLoadoutFieldBits(id uint16, bits int, value uint64) addedLoadoutField {
	w := &storageTestBitWriter{}
	w.writeBits(value, bits)
	return addedLoadoutField{id: id, data: w.data, bits: bits}
}

func addedLoadoutStringField(id uint16, value string) addedLoadoutField {
	body := append([]byte{byte(len(value))}, []byte(value)...)
	return addedLoadoutFieldBytes(id, body)
}

func addedLoadoutPackCustomField(startBits int, blk []byte) addedLoadoutField {
	w := &storageTestBitWriter{}
	n := uint32(len(blk))
	for {
		b := byte(n & 0x7f)
		n >>= 7
		if n != 0 {
			b |= 0x80
		}
		w.writeBits(uint64(b), 8)
		if n == 0 {
			break
		}
	}
	if pad := (8 - ((startBits + w.bits) & 7)) & 7; pad != 0 {
		w.writeBits(0, pad)
	}
	w.writeBytes(blk)
	return addedLoadoutField{id: 0x40, data: w.data, bits: w.bits}
}

func addedLoadoutBuildStorageRecord(fields ...addedLoadoutField) []byte {
	const bitsPerID = 7
	body := &storageTestBitWriter{}
	for _, field := range fields {
		for i := 0; i < field.bits; i++ {
			bit := (field.data[i>>3] >> uint(7-(i&7))) & 1
			body.writeBits(uint64(bit), 1)
		}
	}
	bitsForIndices := (bitsPerID*len(fields) + 7) &^ 7
	offset := 4 + len(body.data) + bitsForIndices/8
	raw := make([]byte, offset, offset+16)
	binary.LittleEndian.PutUint16(raw[0:2], uint16(offset))
	binary.LittleEndian.PutUint16(raw[2:4], uint16(len(fields)|(bitsPerID<<12)))
	copy(raw[4:], body.data)

	indexes := &storageTestBitWriter{}
	for _, field := range fields {
		indexes.writeBits(uint64(field.id), bitsPerID)
	}
	indexes.align()
	indexPos := offset - bitsForIndices/8
	copy(raw[indexPos:], indexes.data)

	sizes := &storageTestBitWriter{}
	standard := map[uint32]uint8{1: 1, 8: 2, 16: 3, 32: 4, 64: 5, 96: 6, 128: 7}
	for _, field := range fields {
		size := uint32(field.bits)
		if header := standard[size]; header != 0 {
			sizes.writeBits(uint64(header), 3)
		} else {
			sizes.writeBits(0, 3)
			sizes.writeCompressed(size)
		}
	}
	sizes.align()
	return append(raw, sizes.data...)
}

func addedLoadoutAppendULEB(dst []byte, value uint32) []byte {
	for {
		b := byte(value & 0x7f)
		value >>= 7
		if value != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if value == 0 {
			return dst
		}
	}
}

func addedLoadoutBuildBLK(slots []LoadoutSlot, rootName string) []byte {
	names := []byte("name\x00Weapon\x00preset\x00slot\x00")
	paramsData := append([]byte(rootName), 0)
	offsets := make([]int, len(slots))
	for i, slot := range slots {
		offsets[i] = len(paramsData)
		paramsData = append(paramsData, slot.Preset...)
		paramsData = append(paramsData, 0)
	}
	type param struct {
		header uint32
		value  uint32
	}
	params := []param{{header: 1 << 24, value: 0}}
	for i, slot := range slots {
		params = append(params,
			param{header: 1<<24 | 2, value: uint32(offsets[i])},
			param{header: 2<<24 | 3, value: uint32(int32(slot.Slot))},
		)
	}
	var out []byte
	out = append(out, 0x01)
	out = addedLoadoutAppendULEB(out, 4)
	out = addedLoadoutAppendULEB(out, uint32(len(names)))
	out = append(out, names...)
	out = addedLoadoutAppendULEB(out, uint32(1+len(slots)))
	out = addedLoadoutAppendULEB(out, uint32(len(params)))
	out = addedLoadoutAppendULEB(out, uint32(len(paramsData)))
	out = append(out, paramsData...)
	for _, p := range params {
		var entry [8]byte
		binary.LittleEndian.PutUint32(entry[0:4], p.header)
		binary.LittleEndian.PutUint32(entry[4:8], p.value)
		out = append(out, entry[:]...)
	}
	out = addedLoadoutAppendULEB(out, 0)
	out = addedLoadoutAppendULEB(out, 1)
	out = addedLoadoutAppendULEB(out, uint32(len(slots)))
	if len(slots) > 0 {
		out = addedLoadoutAppendULEB(out, 1)
	}
	for range slots {
		out = addedLoadoutAppendULEB(out, 2)
		out = addedLoadoutAppendULEB(out, 2)
		out = addedLoadoutAppendULEB(out, 0)
	}
	return out
}

func addedLoadoutParamOffset(blk []byte) int {
	p := 1
	_, n := binary.Uvarint(blk[p:])
	p += n
	namesSize, n := binary.Uvarint(blk[p:])
	p += n + int(namesSize)
	_, n = binary.Uvarint(blk[p:])
	p += n
	_, n = binary.Uvarint(blk[p:])
	p += n
	paramsDataSize, n := binary.Uvarint(blk[p:])
	p += n + int(paramsDataSize)
	return p
}

func addedLoadoutBuildAlignedStorage(blk []byte) []byte {
	f06 := addedLoadoutStringField(0x06, "f_2a_adtw")
	f08 := addedLoadoutStringField(0x08, "custom0")
	start := 32 + f06.bits + f08.bits
	return addedLoadoutBuildStorageRecord(f06, f08, addedLoadoutPackCustomField(start, blk))
}

func addedLoadoutBuildUnalignedStorage(aircraft, name string, blk []byte) []byte {
	f06 := addedLoadoutStringField(0x06, aircraft)
	fOdd := addedLoadoutFieldBits(0x01, 3, 5)
	f08 := addedLoadoutStringField(0x08, name)
	start := 32 + f06.bits + fOdd.bits + f08.bits
	return addedLoadoutBuildStorageRecord(f06, fOdd, f08, addedLoadoutPackCustomField(start, blk))
}

func TestAddedLoadoutUnalignedCustom(t *testing.T) {
	slots := []LoadoutSlot{
		{Slot: 12, Preset: "aim_120c"},
		{Slot: 1, Preset: "aam_3"},
		{Slot: 7, Preset: "python_5"},
	}
	blk := addedLoadoutBuildBLK(slots, "Набор №3")
	raw := addedLoadoutBuildUnalignedStorage("f_2a_adtw", "custom0", blk)
	got, err := UnitStorageLoadout(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := &AircraftLoadout{Aircraft: "f_2a_adtw", Name: "custom0", Slots: slots}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadout = %#v, want %#v", got, want)
	}
}

func TestAddedLoadoutWithoutCustomBLK(t *testing.T) {
	raw := addedLoadoutBuildStorageRecord(
		addedLoadoutStringField(0x06, "su_30sm2"),
		addedLoadoutStringField(0x08, "r77_slot12"),
	)
	got, err := UnitStorageLoadout(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := &AircraftLoadout{Aircraft: "su_30sm2", Name: "r77_slot12"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadout = %#v, want %#v", got, want)
	}

	raw = addedLoadoutBuildStorageRecord(
		addedLoadoutStringField(0x06, "su_30sm2"),
		addedLoadoutStringField(0x08, "r77_slot12"),
		addedLoadoutFieldBits(0x34, 4, 0),
		addedLoadoutFieldBytes(0x40, []byte{0}),
	)
	if got, err = UnitStorageLoadout(raw); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("named preset with empty field 0x40: %+v, %v", got, err)
	}

	emptyBLK := addedLoadoutBuildBLK(nil, "Preset #1")
	raw = addedLoadoutBuildAlignedStorage(emptyBLK)
	got, err = UnitStorageLoadout(raw)
	if err != nil {
		t.Fatal(err)
	}
	want = &AircraftLoadout{Aircraft: "f_2a_adtw", Name: "custom0", Slots: []LoadoutSlot{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty loadout = %#v, want %#v", got, want)
	}
}

func TestAddedLoadoutStorageFieldErrors(t *testing.T) {
	blk := addedLoadoutBuildBLK([]LoadoutSlot{{Slot: 2, Preset: "aim_9l"}}, "Preset #1")
	raw := addedLoadoutBuildUnalignedStorage("f_4f", "custom0", blk)
	for n := 0; n < len(raw); n++ {
		if _, err := UnitStorageLoadout(raw[:n]); err == nil {
			t.Fatalf("prefix of %d/%d bytes was accepted", n, len(raw))
		}
	}

	tests := []struct {
		name string
		raw  []byte
		want error
	}{
		{
			name: "missing aircraft",
			raw:  addedLoadoutBuildStorageRecord(addedLoadoutStringField(0x08, "custom0")),
			want: ErrUnitNameMissing,
		},
		{
			name: "duplicate loadout name",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutStringField(0x08, "custom0"),
				addedLoadoutStringField(0x08, "custom1"),
			),
			want: ErrStorageLayout,
		},
		{
			name: "duplicate custom blk",
			raw: func() []byte {
				valid := addedLoadoutBuildBLK([]LoadoutSlot{{Slot: 1, Preset: "p1"}}, "Preset #1")
				f06 := addedLoadoutStringField(0x06, "f_4f")
				f08 := addedLoadoutStringField(0x08, "custom0")
				start := 32 + f06.bits + f08.bits
				f40 := addedLoadoutPackCustomField(start, valid)
				return addedLoadoutBuildStorageRecord(f06, f08, f40, f40)
			}(),
			want: ErrStorageLayout,
		},
		{
			name: "bad loadout length",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutFieldBytes(0x08, []byte{5, 'a', 'b'}),
			),
			want: ErrStorageLayout,
		},
		{
			name: "loadout name nul",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutFieldBytes(0x08, []byte{2, 'a', 0}),
			),
			want: ErrStorageLayout,
		},
		{
			name: "loadout size not bytes",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutFieldBits(0x08, 4, 0),
			),
			want: ErrStorageLayout,
		},
		{
			name: "zero blk byte count",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutFieldBytes(0x40, []byte{0}),
			),
			want: ErrStorageLayout,
		},
		{
			name: "truncated blk varint",
			raw: addedLoadoutBuildStorageRecord(
				addedLoadoutStringField(0x06, "f_4f"),
				addedLoadoutFieldBytes(0x40, []byte{0x80}),
			),
			want: ErrStorageLayout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := UnitStorageLoadout(tt.raw); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("count mismatch", func(t *testing.T) {
		f06 := addedLoadoutStringField(0x06, "f_4f")
		f08 := addedLoadoutStringField(0x08, "custom0")
		start := 32 + f06.bits + f08.bits
		w := &storageTestBitWriter{}
		w.writeCompressed(uint32(len(blk) + 1))
		w.writeBytes(blk)
		raw := addedLoadoutBuildStorageRecord(f06, f08, addedLoadoutField{id: 0x40, data: w.data, bits: w.bits})
		if _, err := UnitStorageLoadout(raw); !errors.Is(err, ErrStorageLayout) {
			t.Fatalf("error = %v, want ErrStorageLayout (start %d)", err, start)
		}
	})

	t.Run("wraps blk errors", func(t *testing.T) {
		bad := append([]byte(nil), blk...)
		bad[0] = 0x02
		raw := addedLoadoutBuildAlignedStorage(bad)
		if _, err := UnitStorageLoadout(raw); !errors.Is(err, ErrStorageLayout) {
			t.Fatalf("error = %v, want ErrStorageLayout", err)
		}
	})
}

func TestAddedLoadoutBLKRejectsMalformed(t *testing.T) {
	slots := []LoadoutSlot{{Slot: 2, Preset: "p1"}, {Slot: 5, Preset: "p2"}}
	base := addedLoadoutBuildBLK(slots, "Preset #1")
	paramOff := addedLoadoutParamOffset(base)
	rootOff := paramOff + (1+2*len(slots))*8
	childOff := rootOff + 4
	namesEnd := 1
	_, n := binary.Uvarint(base[namesEnd:])
	namesEnd += n
	namesSize, n := binary.Uvarint(base[namesEnd:])
	namesEnd += n + int(namesSize)

	clone := func(mutate func([]byte) []byte) []byte {
		return mutate(append([]byte(nil), base...))
	}
	tests := []struct {
		name string
		blk  []byte
	}{
		{name: "empty", blk: nil},
		{name: "unsupported format", blk: clone(func(b []byte) []byte { b[0] = 0x02; return b })},
		{name: "trailing byte", blk: clone(func(b []byte) []byte { return append(b, 0) })},
		{name: "zero blocks", blk: clone(func(b []byte) []byte { b[namesEnd] = 0; return b })},
		{name: "names count mismatch", blk: clone(func(b []byte) []byte { b[1] = 5; return b })},
		{name: "names truncated", blk: clone(func(b []byte) []byte { b[2] = 0x7f; return b })},
		{name: "overlong leb", blk: []byte{0x01, 0x80, 0x80, 0x80, 0x80, 0x80}},
		{name: "leb overflow", blk: []byte{0x01, 0xff, 0xff, 0xff, 0xff, 0x1f}},
		{name: "string offset oob", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+4:], 0x7ffffffe)
			return b
		})},
		{name: "string name oob", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+4:], 0xffffffff)
			return b
		})},
		{name: "param key oob", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff:], 1<<24|200)
			return b
		})},
		{name: "param type unsupported", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+8:], 3<<24|2)
			return b
		})},
		{name: "root tag", blk: clone(func(b []byte) []byte { b[rootOff] = 1; return b })},
		{name: "root children", blk: clone(func(b []byte) []byte { b[rootOff+2] = 1; return b })},
		{name: "root fields", blk: clone(func(b []byte) []byte { b[rootOff+1] = 0; return b })},
		{name: "root first child", blk: clone(func(b []byte) []byte { b[rootOff+3] = 2; return b })},
		{name: "root key", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff:], 1<<24|2)
			return b
		})},
		{name: "weapon tag zero", blk: clone(func(b []byte) []byte { b[childOff] = 0; return b })},
		{name: "weapon tag name", blk: clone(func(b []byte) []byte { b[childOff] = 1; return b })},
		{name: "weapon tag oob", blk: clone(func(b []byte) []byte { b[childOff] = 99; return b })},
		{name: "weapon fields", blk: clone(func(b []byte) []byte { b[childOff+1] = 1; return b })},
		{name: "weapon nested", blk: clone(func(b []byte) []byte {
			b[childOff+2] = 1
			return append(append(append([]byte(nil), b[:childOff+3]...), 0), b[childOff+3:]...)
		})},
		{name: "preset wrong type", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+8:], 2<<24|2)
			return b
		})},
		{name: "slot wrong type", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+16:], 1<<24|3)
			return b
		})},
		{name: "duplicate preset", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+16:], 2<<24|2)
			return b
		})},
		{name: "unknown weapon field", blk: clone(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[paramOff+8:], 1<<24|0)
			return b
		})},
		{name: "string too long", blk: addedLoadoutBuildBLK(
			[]LoadoutSlot{{Slot: 1, Preset: strings.Repeat("x", maxLoadoutBLKStringBytes+1)}},
			"Preset #1",
		)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeLoadoutBLK(tt.blk); err == nil {
				t.Fatal("malformed BLK was accepted")
			}
		})
	}
	for n := 0; n < len(base); n++ {
		if _, err := decodeLoadoutBLK(base[:n]); err == nil {
			t.Fatalf("prefix of %d/%d bytes was accepted", n, len(base))
		}
	}
}
