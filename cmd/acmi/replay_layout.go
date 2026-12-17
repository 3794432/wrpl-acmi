package main

import (
	"github.com/maxsupermanhd/wrpl-inspector/v3/wrpl"
	packetecs2 "github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/ecs2"
	packetfm "github.com/maxsupermanhd/wrpl-inspector/v3/wrpl/packet/parser/fm"
)

func newReplayECSParser(header wrpl.WRPLHeader, maps packetecs2.ComponentHashMaps) *packetecs2.PacketECSParser {
	p := packetecs2.NewPacketECSParser(maps)
	p.ConstructionReservedByte = header.UsesModernLayout()
	// Preserve identities when a newer replay adds an unnamed fixed-width
	// POD component. Unknown variable-width types and known fields with missing
	// serializers still fail; no semantics are guessed for the opaque bytes.
	p.AllowMissingPODDataComponents = true
	return p
}

// newReplayFMParser builds the flight-model parser with the wire-layout options
// selected by the replay version. The December 2026 revision (0x00018C37) adds
// an optional engine pre-field and an optional target-designation tail field;
// earlier revisions keep the original layout.
func newReplayFMParser(header wrpl.WRPLHeader, mgr *packetecs2.EntityManager) *packetfm.PacketFlightModelParser {
	extended := header.UsesFMExtendedFields()
	return &packetfm.PacketFlightModelParser{
		KeepResults:     true,
		ECS:             mgr,
		EnginePreField:  extended,
		TargetExtraTail: extended,
	}
}
