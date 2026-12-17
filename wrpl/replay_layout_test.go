package wrpl

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"
)

func TestReplayLayoutVersionBoundary(t *testing.T) {
	for _, tc := range []struct {
		version int32
		modern  bool
	}{
		{0x00018C1B, false},
		{0x00018C1C, true},
		{0x00018C28, true},
		{0x00018C29, true},
	} {
		if got := (WRPLHeader{Version: tc.version}).UsesModernLayout(); got != tc.modern {
			t.Errorf("version %#x: modern=%v, want %v", tc.version, got, tc.modern)
		}
	}
}

func TestFMExtendedFieldsVersionBoundary(t *testing.T) {
	for _, tc := range []struct {
		version  int32
		extended bool
	}{
		{0x00018C1C, false},
		{0x00018C2D, false},
		{0x00018C36, false},
		{0x00018C37, true},
		{0x00018C38, true},
	} {
		if got := (WRPLHeader{Version: tc.version}).UsesFMExtendedFields(); got != tc.extended {
			t.Errorf("version %#x: extended=%v, want %v", tc.version, got, tc.extended)
		}
	}
}

func TestOpenReplayModernRevisions(t *testing.T) {
	for _, version := range []int32{0x00018C1C, 0x00018C28, 0x00018C29} {
		t.Run(fmt.Sprintf("%x", version), func(t *testing.T) {
			settings := []byte("settings start at byte 1234, not byte 1226")
			packets := encodeTestPackets(t, []testPacketSpec{{packetType: replayPacketEndMarker}})
			results := []byte("results payload")
			path := writeTestReplayPart(t, t.TempDir(), testReplayConfig{
				version: version, settings: settings, packetStream: packets, results: results,
			})
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			r, err := OpenReplay(f, true, true, true)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if !bytes.Equal(r.Settings, settings) || !bytes.Equal(r.Results, results) {
				t.Fatalf("settings=%q results=%q", r.Settings, r.Results)
			}
			got, err := io.ReadAll(r.PacketStream)
			if err != nil || !bytes.Equal(got, packets) {
				t.Fatalf("packet stream=%x error=%v, want %x", got, err, packets)
			}
		})
	}
}

func TestOpenReplayReadSeekerStopsAtResults(t *testing.T) {
	packets := encodeTestPackets(t, []testPacketSpec{{packetType: replayPacketEndMarker}})
	results := []byte("results bytes outside the Zstd stream")
	path := writeTestReplayPart(t, t.TempDir(), testReplayConfig{
		version: 0x00018C1C, packetStream: packets, results: results,
	})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Hide ReadAt to exercise the sequential packet-stream path.
	reader := struct{ io.ReadSeeker }{bytes.NewReader(raw)}
	replay, err := OpenReplay(reader, false, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	got, err := io.ReadAll(replay.PacketStream)
	if err != nil || !bytes.Equal(got, packets) {
		t.Fatalf("packet stream=%x error=%v, want %x", got, err, packets)
	}
	if !bytes.Equal(replay.Results, results) {
		t.Fatalf("results=%q, want %q", replay.Results, results)
	}
}
