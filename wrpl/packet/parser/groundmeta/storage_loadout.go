package groundmeta

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/danet"
)

const (
	maxLoadoutBLKNames       = 256
	maxLoadoutBLKBlocks      = 256
	maxLoadoutBLKParams      = 1024
	maxLoadoutBLKStringBytes = 4096
)

// LoadoutSlot is one slot and preset pair from a custom loadout BLK.
type LoadoutSlot struct {
	Slot   int
	Preset string
}

// AircraftLoadout is the aircraft model, loadout name, and custom BLK slots.
type AircraftLoadout struct {
	Aircraft string
	Name     string
	Slots    []LoadoutSlot
}

// UnitStorageLoadout decodes the aircraft name (0x06), loadout name (0x08),
// and custom loadout BLK (0x40) from a unit storage payload.
func UnitStorageLoadout(raw []byte) (*AircraftLoadout, error) {
	layout, err := readStorageLayout(raw)
	if err != nil {
		return nil, err
	}
	aircraft, err := UnitStorageUnitName(raw)
	if err != nil {
		return nil, err
	}

	out := &AircraftLoadout{Aircraft: aircraft}
	start := 32
	haveName := false
	haveCustom := false
	for i := 0; i < layout.fields; i++ {
		idx := layout.indexes[i]
		size := int(layout.sizes[i])
		switch idx {
		case 0x08:
			if haveName {
				return nil, fmt.Errorf("%w: duplicate field 0x8", ErrStorageLayout)
			}
			haveName = true
			name, err := readStorageLoadoutName(raw, start, size)
			if err != nil {
				return nil, err
			}
			out.Name = name
		case 0x40:
			if haveCustom {
				return nil, fmt.Errorf("%w: duplicate field 0x40", ErrStorageLayout)
			}
			haveCustom = true
			blk, err := readStorageCustomLoadout(raw, start, size)
			if err != nil {
				return nil, err
			}
			if len(blk) == 0 {
				break
			}
			slots, err := decodeLoadoutBLK(blk)
			if err != nil {
				return nil, fmt.Errorf("%w: field 0x40: %v", ErrStorageLayout, err)
			}
			out.Slots = slots
		}
		start += size
	}
	if haveCustom && out.Slots == nil && (out.Name == "" || strings.HasPrefix(out.Name, "custom")) {
		return nil, fmt.Errorf("%w: missing custom BLK payload", ErrStorageLayout)
	}
	return out, nil
}

func readStorageLoadoutName(raw []byte, start, size int) (string, error) {
	if start < 0 || size < 8 || size%8 != 0 || start > len(raw)*8-size {
		return "", fmt.Errorf("%w: field 0x8 has invalid size %d at bit %d", ErrStorageLayout, size, start)
	}
	r := danet.NewBitReader(raw)
	r.BitOffset = start
	n, err := r.ReadByte()
	if err != nil {
		return "", fmt.Errorf("%w: reading field 0x8 length: %v", ErrStorageLayout, err)
	}
	if int(n)+1 > size/8 {
		return "", fmt.Errorf("%w: field 0x8 length %d exceeds field size %d", ErrStorageLayout, n, size)
	}
	buf := make([]byte, int(n))
	if n > 0 {
		if _, err = r.Read(buf); err != nil {
			return "", fmt.Errorf("%w: reading field 0x8 value: %v", ErrStorageLayout, err)
		}
	}
	if bytes.IndexByte(buf, 0) >= 0 {
		return "", fmt.Errorf("%w: field 0x8 contains NUL", ErrStorageLayout)
	}
	return string(buf), nil
}

func readStorageCustomLoadout(raw []byte, start, size int) ([]byte, error) {
	if start < 0 || size <= 0 || start > len(raw)*8-size {
		return nil, fmt.Errorf("%w: field 0x40 bounds %d..%d outside %d bits", ErrStorageLayout, start, start+size, len(raw)*8)
	}
	end := start + size
	r := danet.NewBitReader(raw)
	r.BitOffset = start
	byteCount, err := readStorageCompressedUint32(r, end, "field 0x40 byte count")
	if err != nil {
		return nil, err
	}
	// A named preset can carry a zero length, with no following alignment
	// bits. Only a nonempty embedded DataBlock is byte-aligned.
	if byteCount == 0 && r.BitOffset == end {
		return nil, nil
	}
	r.AlignToByteBoundary()
	if r.BitOffset > end {
		return nil, fmt.Errorf("%w: field 0x40 byte count alignment exceeds field", ErrStorageLayout)
	}
	if byteCount == 0 {
		return nil, fmt.Errorf("%w: field 0x40 byte count is zero", ErrStorageLayout)
	}
	if uint64(byteCount)*8 != uint64(end-r.BitOffset) {
		return nil, fmt.Errorf("%w: field 0x40 byte count %d does not fill field", ErrStorageLayout, byteCount)
	}
	length := int(byteCount)
	copyStart := r.BitOffset / 8
	if copyStart < 0 || copyStart > len(raw) || length > len(raw)-copyStart {
		return nil, fmt.Errorf("%w: field 0x40 data exceeds storage", ErrStorageLayout)
	}
	return raw[copyStart : copyStart+length], nil
}

func decodeLoadoutBLK(data []byte) ([]LoadoutSlot, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty BLK")
	}
	if data[0] != 0x01 {
		return nil, fmt.Errorf("unsupported BLK format 0x%02x", data[0])
	}
	p := 1
	namesCount, err := readLoadoutULEB32(data, &p)
	if err != nil {
		return nil, fmt.Errorf("BLK names count: %w", err)
	}
	if namesCount == 0 || namesCount > maxLoadoutBLKNames {
		return nil, fmt.Errorf("BLK names count %d", namesCount)
	}
	namesSize, err := readLoadoutULEB32(data, &p)
	if err != nil {
		return nil, fmt.Errorf("BLK names size: %w", err)
	}
	if uint64(namesSize) > uint64(len(data)-p) {
		return nil, fmt.Errorf("BLK names table truncated")
	}
	namesRaw := data[p : p+int(namesSize)]
	p += int(namesSize)
	names, err := parseLoadoutBLKNames(namesRaw, int(namesCount))
	if err != nil {
		return nil, err
	}

	blocksCount, err := readLoadoutULEB32(data, &p)
	if err != nil {
		return nil, fmt.Errorf("BLK blocks count: %w", err)
	}
	if blocksCount == 0 || blocksCount > maxLoadoutBLKBlocks {
		return nil, fmt.Errorf("BLK blocks count %d", blocksCount)
	}
	paramsCount, err := readLoadoutULEB32(data, &p)
	if err != nil {
		return nil, fmt.Errorf("BLK params count: %w", err)
	}
	if paramsCount > maxLoadoutBLKParams {
		return nil, fmt.Errorf("BLK params count %d", paramsCount)
	}
	paramsDataSize, err := readLoadoutULEB32(data, &p)
	if err != nil {
		return nil, fmt.Errorf("BLK params data size: %w", err)
	}
	if uint64(paramsDataSize) > uint64(len(data)-p) {
		return nil, fmt.Errorf("BLK params data truncated")
	}
	paramsData := data[p : p+int(paramsDataSize)]
	p += int(paramsDataSize)
	paramsInfoSize := uint64(paramsCount) * 8
	if paramsInfoSize > uint64(len(data)-p) {
		return nil, fmt.Errorf("BLK params info truncated")
	}
	paramsInfo := data[p : p+int(paramsInfoSize)]
	p += int(paramsInfoSize)

	params, err := decodeLoadoutBLKParams(paramsInfo, paramsData, names, int(paramsCount))
	if err != nil {
		return nil, err
	}

	slots := make([]LoadoutSlot, 0, int(blocksCount)-1)
	paramPos := 0
	for blockIndex := 0; blockIndex < int(blocksCount); blockIndex++ {
		tag, err := readLoadoutULEB32(data, &p)
		if err != nil {
			return nil, fmt.Errorf("BLK block %d tag: %w", blockIndex, err)
		}
		fieldCount, err := readLoadoutULEB32(data, &p)
		if err != nil {
			return nil, fmt.Errorf("BLK block %d fields: %w", blockIndex, err)
		}
		childCount, err := readLoadoutULEB32(data, &p)
		if err != nil {
			return nil, fmt.Errorf("BLK block %d children: %w", blockIndex, err)
		}
		var firstChild uint32
		if childCount > 0 {
			firstChild, err = readLoadoutULEB32(data, &p)
			if err != nil {
				return nil, fmt.Errorf("BLK block %d first child: %w", blockIndex, err)
			}
		}
		if fieldCount > paramsCount || int(fieldCount) > len(params)-paramPos {
			return nil, fmt.Errorf("BLK block %d fields exceed params", blockIndex)
		}
		fields := params[paramPos : paramPos+int(fieldCount)]
		paramPos += int(fieldCount)

		if blockIndex == 0 {
			if tag != 0 {
				return nil, fmt.Errorf("BLK root tag %d", tag)
			}
			if childCount != blocksCount-1 {
				return nil, fmt.Errorf("BLK root children %d, want %d", childCount, blocksCount-1)
			}
			if childCount > 0 && firstChild != 1 {
				return nil, fmt.Errorf("BLK root first child %d, want 1", firstChild)
			}
			if len(fields) == 1 && (fields[0].key != "name" || fields[0].kind != 1) {
				return nil, fmt.Errorf("BLK root has unsupported field %q", fields[0].key)
			}
			if len(fields) > 1 {
				return nil, fmt.Errorf("BLK root has %d fields", len(fields))
			}
			continue
		}

		if childCount != 0 {
			return nil, fmt.Errorf("BLK block %d is nested", blockIndex)
		}
		if tag == 0 || uint64(tag-1) >= uint64(len(names)) {
			return nil, fmt.Errorf("BLK block %d has invalid tag %d", blockIndex, tag)
		}
		if !strings.EqualFold(names[tag-1], "weapon") {
			return nil, fmt.Errorf("BLK block %d is %q, want Weapon", blockIndex, names[tag-1])
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("BLK weapon block %d has %d fields", blockIndex, len(fields))
		}

		var slot int32
		var preset string
		haveSlot := false
		havePreset := false
		for _, field := range fields {
			switch field.key {
			case "slot":
				if haveSlot || field.kind != 2 {
					return nil, fmt.Errorf("BLK weapon block %d has invalid slot", blockIndex)
				}
				haveSlot = true
				slot = field.num
			case "preset":
				if havePreset || field.kind != 1 {
					return nil, fmt.Errorf("BLK weapon block %d has invalid preset", blockIndex)
				}
				havePreset = true
				preset = field.str
			default:
				return nil, fmt.Errorf("BLK weapon block %d has unsupported field %q", blockIndex, field.key)
			}
		}
		if !haveSlot || !havePreset {
			return nil, fmt.Errorf("BLK weapon block %d is missing slot or preset", blockIndex)
		}
		slots = append(slots, LoadoutSlot{Slot: int(slot), Preset: preset})
	}
	if paramPos != len(params) {
		return nil, fmt.Errorf("BLK consumed %d of %d params", paramPos, len(params))
	}
	if p != len(data) {
		return nil, fmt.Errorf("BLK has %d trailing bytes", len(data)-p)
	}
	return slots, nil
}

type loadoutBLKParam struct {
	key  string
	kind byte
	str  string
	num  int32
}

func decodeLoadoutBLKParams(info, strtab []byte, names []string, count int) ([]loadoutBLKParam, error) {
	params := make([]loadoutBLKParam, count)
	for i := 0; i < count; i++ {
		entry := info[i*8 : i*8+8]
		header := binary.LittleEndian.Uint32(entry[0:4])
		value := binary.LittleEndian.Uint32(entry[4:8])
		keyIndex := header & 0xffffff
		if keyIndex >= uint32(len(names)) {
			return nil, fmt.Errorf("BLK param %d key %d out of range", i, keyIndex)
		}
		param := loadoutBLKParam{key: names[keyIndex], kind: byte(header >> 24)}
		switch param.kind {
		case 1:
			if value&0x80000000 != 0 {
				nameIndex := value & 0x7fffffff
				if nameIndex >= uint32(len(names)) {
					return nil, fmt.Errorf("BLK param %d string name %d out of range", i, nameIndex)
				}
				param.str = names[nameIndex]
				break
			}
			offset := int(value)
			if offset < 0 || offset >= len(strtab) {
				return nil, fmt.Errorf("BLK param %d string offset %d out of range", i, value)
			}
			rest := strtab[offset:]
			if len(rest) > maxLoadoutBLKStringBytes+1 {
				rest = rest[:maxLoadoutBLKStringBytes+1]
			}
			end := bytes.IndexByte(rest, 0)
			if end < 0 {
				return nil, fmt.Errorf("BLK param %d string is unterminated or too long", i)
			}
			param.str = string(rest[:end])
		case 2:
			param.num = int32(value)
		default:
			return nil, fmt.Errorf("BLK param %d has unsupported type %d", i, param.kind)
		}
		params[i] = param
	}
	return params, nil
}

func parseLoadoutBLKNames(raw []byte, count int) ([]string, error) {
	if count <= 0 || count > maxLoadoutBLKNames {
		return nil, fmt.Errorf("BLK names count %d", count)
	}
	trimmed := bytes.TrimRight(raw, "\x00")
	if len(trimmed) == 0 {
		if count != 1 {
			return nil, fmt.Errorf("BLK name table has fewer than %d names", count)
		}
		return []string{""}, nil
	}
	names := make([]string, 0, count)
	start := 0
	for i := 0; i < count; i++ {
		rel := bytes.IndexByte(trimmed[start:], 0)
		if i == count-1 {
			if rel >= 0 {
				return nil, fmt.Errorf("BLK name table has more than %d names", count)
			}
			names = append(names, string(trimmed[start:]))
			start = len(trimmed)
			break
		}
		if rel < 0 {
			return nil, fmt.Errorf("BLK name table has fewer than %d names", count)
		}
		names = append(names, string(trimmed[start:start+rel]))
		start += rel + 1
	}
	if start != len(trimmed) {
		return nil, fmt.Errorf("BLK name table length mismatch")
	}
	return names, nil
}

func readLoadoutULEB32(data []byte, pos *int) (uint32, error) {
	var value uint64
	for i := 0; i < 5; i++ {
		if *pos < 0 || *pos >= len(data) {
			return 0, fmt.Errorf("truncated ULEB128")
		}
		b := data[*pos]
		*pos = *pos + 1
		if i == 4 && b&0xf0 != 0 {
			return 0, fmt.Errorf("ULEB128 exceeds uint32")
		}
		value |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			if value > uint64(^uint32(0)) {
				return 0, fmt.Errorf("ULEB128 exceeds uint32")
			}
			return uint32(value), nil
		}
	}
	return 0, fmt.Errorf("overlong ULEB128")
}
