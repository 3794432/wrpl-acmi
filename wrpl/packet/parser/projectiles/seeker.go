package projectiles

import "math"

const (
	seekerRadarBits                 = 607
	seekerRadarTransitionBits       = 639
	seekerRadarModernBits           = 609
	seekerRadarModernTransitionBits = 641
	seekerIRBits                    = 283
)

// SeekerKind identifies only the fixed layouts established for the in-flight
// WeaponSync seeker block. It does not infer guidance from a missile model.
type SeekerKind string

const (
	SeekerKindUnknown SeekerKind = "Unknown"
	SeekerKindRadar   SeekerKind = "Radar"
	SeekerKindIR      SeekerKind = "IR"
	SeekerKindOptical SeekerKind = "Optical"
)

// SeekerMode is the state carried by a radar block. IR blocks have no lock
// bit, so their mode remains Unknown even while a line of sight is available.
type SeekerMode string

const (
	SeekerModeUnknown SeekerMode = "Unknown"
	SeekerModeSearch  SeekerMode = "Search"
	SeekerModeTrack   SeekerMode = "Track"
)

// SeekerState is a validated interpretation of one opaque seeker block. The
// wire bytes are always retained. Value flags are false when the layout is
// unknown or a field fails finite/range/line-of-sight validation.
type SeekerState struct {
	Kind       SeekerKind
	Mode       SeekerMode
	Transition bool
	BitLength  uint16
	// RawBits uses the exact danet.ReadBits representation: full bytes are
	// high-aligned and the final partial byte is right-aligned. BitLength is
	// the authoritative consumed length.
	RawBits           []byte
	TargetEstimate    [3]float32
	HasTargetEstimate bool
	LineOfSight       [3]float32
	HasLineOfSight    bool
	OpticalLOSOffset  uint16
	RangeMeters       uint16
	HasRange          bool
}

// SeekerState returns a copy of the retained block and its safely decoded
// fields. The boolean is true whenever a complete unguided tail contains a
// seeker block, including an unrecognized layout. Unknown layouts expose the
// raw bytes and length while leaving all value flags false.
func (m RawMotion) SeekerState() (SeekerState, bool) {
	if !m.Complete || !m.HasTail || m.HasGuidance || !m.HasSeekerBlock {
		return SeekerState{}, false
	}
	if len(m.SeekerRawBits) < (int(m.SeekerBitLength)+7)/8 {
		return SeekerState{}, false
	}
	state := SeekerState{
		Kind:      SeekerKindUnknown,
		Mode:      SeekerModeUnknown,
		BitLength: m.SeekerBitLength,
		RawBits:   append([]byte(nil), m.SeekerRawBits...),
	}
	// New optical records can be the same length as legacy radar records.
	// Inspect the family byte and validate the packed unit vector first.
	if state.BitLength >= 277 && state.RawBits[0] == 0 && decodeOpticalSeeker(&state) {
		return state, true
	}
	if state.BitLength >= 311 && state.RawBits[0] == 3 && decodeShortRadarSeeker(&state) {
		return state, true
	}
	switch m.SeekerBitLength {
	case seekerRadarBits, seekerRadarModernBits:
		state.Kind = SeekerKindRadar
		mode, ok := readSeekerMSBBits(state.RawBits, state.BitLength, 8, 3)
		if !ok {
			return state, true
		}
		switch mode {
		case 0b111:
			state.Mode = SeekerModeTrack
		case 0b001:
			state.Mode = SeekerModeSearch
		default:
			return state, true
		}
		if state.BitLength == seekerRadarModernBits {
			decodeRadarSeekerValues(&state, 12, 342, 456)
		} else {
			decodeRadarSeekerValues(&state, 11, 340, 454)
		}
	case seekerRadarTransitionBits:
		state.Kind = SeekerKindRadar
		mode, ok := readSeekerMSBBits(state.RawBits, state.BitLength, 8, 3)
		if !ok || mode != 0b100 {
			return state, true
		}
		state.Mode = SeekerModeTrack
		state.Transition = true
		decodeRadarSeekerValues(&state, 43, 372, 486)
	case seekerRadarModernTransitionBits:
		state.Kind = SeekerKindRadar
		mode, ok := readSeekerMSBBits(state.RawBits, state.BitLength, 8, 3)
		if !ok || (mode != 0b100 && mode != 0b101) {
			return state, true
		}
		// Both codes occur when the following sample resumes either search or
		// track. Recover the geometry without asserting a lock for this frame.
		state.Transition = true
		decodeRadarSeekerValues(&state, 44, 374, 488)
	case seekerIRBits:
		state.Kind = SeekerKindIR
		readSeekerLOS(&state, 58)
	}
	return state, true
}

// Air-to-air IR and air-to-ground TV/IIR share this family. A 290-bit
// extension precedes LOS on inertially guided missiles. The 96-bit suffix
// seen on ground attacks does not move LOS. No lock state is inferred.
func decodeOpticalSeeker(state *SeekerState) bool {
	header := uint16(state.RawBits[1])<<3 | uint16(state.RawBits[2]>>5)
	var offset uint16
	switch state.BitLength {
	case 277, 373:
		if header != 0x21 {
			return false
		}
		offset = 51
	case 285, 381:
		if header != 0x24 {
			return false
		}
		offset = 59
	case 567, 663:
		if header != 0x03 && header != 0x23 && header != 0x2b {
			return false
		}
		offset = 341
	case 575, 583, 671:
		if header != 0x03 && header != 0x23 && header != 0x2b && header != 0x24 {
			return false
		}
		offset = 349
	case 599, 607:
		if state.RawBits[1] != 3 {
			return false
		}
		offset = state.BitLength - 226
	default:
		return false
	}
	readSeekerLOSWithTolerance(state, offset, 0.0001)
	// Some 575-bit frames carry an extra byte after the shorter layout.
	if !state.HasLineOfSight && state.BitLength == 575 && header == 0x2b {
		offset = 341
		readSeekerLOSWithTolerance(state, offset, 0.0001)
	}
	if state.HasLineOfSight {
		state.Kind = SeekerKindOptical
		state.OpticalLOSOffset = offset
	}
	return true
}

func decodeShortRadarSeeker(state *SeekerState) bool {
	switch state.BitLength {
	case 311, 312, 343, 601, 633:
		readSeekerLOSWithTolerance(state, state.BitLength-267, 0.0001)
	default:
		return false
	}
	if state.HasLineOfSight {
		state.Kind = SeekerKindRadar
	}
	return true
}

func decodeRadarSeekerValues(state *SeekerState, targetOffset int, losOffset uint16, rangeOffset int) {
	var estimate [3]float32
	for i := range estimate {
		bits, ok := readSeekerLEBits(state.RawBits, state.BitLength, targetOffset+i*32, 32)
		if !ok {
			return
		}
		estimate[i] = math.Float32frombits(uint32(bits))
	}
	if validSeekerPosition(estimate) {
		state.TargetEstimate = estimate
		state.HasTargetEstimate = true
	}
	readSeekerLOS(state, losOffset)
	if value, ok := readSeekerLEBits(state.RawBits, state.BitLength, rangeOffset, 16); ok {
		state.RangeMeters = uint16(value)
		state.HasRange = true
	}
}

func readSeekerLOS(state *SeekerState, offset uint16) {
	readSeekerLOSWithTolerance(state, offset, 0.02)
}

func readSeekerLOSWithTolerance(state *SeekerState, offset uint16, tolerance float64) {
	var los [3]float32
	for i := range los {
		bits, ok := readSeekerLEBits(state.RawBits, state.BitLength, int(offset)+i*16, 16)
		if !ok {
			return
		}
		los[i] = float32(int16(uint16(bits))) / 32767
	}
	norm2 := float64(los[0])*float64(los[0]) + float64(los[1])*float64(los[1]) + float64(los[2])*float64(los[2])
	if !finiteSeekerValues(los[:]) || math.Abs(math.Sqrt(norm2)-1) > tolerance {
		return
	}
	state.LineOfSight = los
	state.HasLineOfSight = true
}

func validSeekerPosition(values [3]float32) bool {
	if !finiteSeekerValues(values[:]) {
		return false
	}
	for _, value := range values {
		if math.Abs(float64(value)) > maxCoordinate {
			return false
		}
	}
	return true
}

func finiteSeekerValues(values []float32) bool {
	for _, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
	}
	return true
}

// readSeekerLEBits reconstructs a little-endian multi-byte value from an
// arbitrary bit offset. Each wire byte is MSB first; bytes are assembled from
// least significant to most significant.
func readSeekerLEBits(raw []byte, bitLength uint16, offset, width int) (uint64, bool) {
	if width < 1 || width > 32 || offset < 0 || offset+width > int(bitLength) {
		return 0, false
	}
	if len(raw) < (int(bitLength)+7)/8 {
		return 0, false
	}
	var value uint64
	for byteIndex := 0; byteIndex*8 < width; byteIndex++ {
		var wireByte byte
		for bit := 0; bit < 8 && byteIndex*8+bit < width; bit++ {
			position := offset + byteIndex*8 + bit
			if raw[position/8]&(1<<uint(7-position%8)) != 0 {
				wireByte |= 1 << uint(7-bit)
			}
		}
		value |= uint64(wireByte) << uint(byteIndex*8)
	}
	return value, true
}

// readSeekerMSBBits reads a short bit field whose first wire bit is the most
// significant bit of the value, as used by the three-bit radar mode field.
func readSeekerMSBBits(raw []byte, bitLength uint16, offset, width int) (uint64, bool) {
	if width < 1 || width > 32 || offset < 0 || offset+width > int(bitLength) {
		return 0, false
	}
	if len(raw) < (int(bitLength)+7)/8 {
		return 0, false
	}
	var value uint64
	for bit := 0; bit < width; bit++ {
		position := offset + bit
		value <<= 1
		if raw[position/8]&(1<<uint(7-position%8)) != 0 {
			value |= 1
		}
	}
	return value, true
}
