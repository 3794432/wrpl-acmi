# Recorded radar and post-launch seeker states

[简体中文](ACMI_SENSOR_STATES.zh-CN.md) · [Export guide](acmi-export.md)

`-missile-seeker` and `-radar-modes` default to true. They are independent of
`-radar-locks`, which exports aircraft target designations. Disable either new
feature with `-missile-seeker=false` or `-radar-modes=false`. ACMI 2.1 remains the
default; no add-on is required to read the native properties or labels.

## Native properties and display

| Data | Native ACMI representation | Limit |
| --- | --- | --- |
| Recorded radar on/off and pointing | `RadarMode=0/1`, `RadarAzimuth`, `RadarElevation` | Unknown state clears the display with 0; `WT_RadarMode=unknown` distinguishes this from observed off. |
| Game sensor mode | `Label`, such as `TWS MED` | Display names are mapped separately; `WT_RadarPattern` retains the exact original ID. No invented Tacview numeric value for TWS, STT, or PD. |
| Radar seeker tracking | `LockedTargetMode=1`, supported `LockedTargetRange` | Distance is the seeker's reported estimate, not a geometric ground-truth distance. |
| Missile target reference | `LockedTarget` with `WT_SeekerTargetSource=TrackEstimate` | Only a 609-bit radar `TRK` target estimate can produce it; the aircraft target is inferred, not decoded as a UID. |
| Explicit ARH seeker search/tracking | `RadarMode=1` on the missile | A radar seeker block alone does not prove active-radar guidance. |
| Detailed seeker state | Native `Label`: `SRC` (search), `TRK` (track), `N/A` (unknown/unavailable), appended to the existing INS label | IR blocks have no established lock bit; zero timer is not treated as proof of lock. |
| Confirmed missile identity | Native `Name` and related existing naming properties | Ambiguous identities remain unresolved. |

The native properties and `WT_*` provenance fields passed a Tacview 1.9.4.200
batch import and save test in ACMI 2.1. Numeric empty assignments were normalized
to zero by Tacview, so provenance is essential when distinguishing unavailable
data from observed off/no lock. This checks file ingestion and persistence,
not every visual panel. A local 1.9.5 executable did not produce a saved file
in the attempted batch run; its runtime import is not claimed as verified.

## Evidence and interpretation

The projectile parser retains bounded raw seeker blocks. It supports 607-bit
and 609-bit radar search/track, 639-bit and 641-bit radar transitions, and
283-bit IR. In replay revision `0x00018C2D`, the 609-bit radar layout keeps the
mode at bits 8–10 and moves the target estimate, line of sight, and range to
bit offsets 12, 342, and 456. The 641-bit transition moves those values another
32 bits forward. Its geometry is available, while its lock state is unknown.
Unknown lengths remain opaque. Finite coordinates and plausible unit line-of-sight
vectors are required before values are exported. Missile `LockedTarget` uses the
restricted track-estimate match below; no body-relative missile angles are
fabricated from its course.

Missile `LockedTarget` is part of the default `-missile-seeker` export. It is written
only for a 609-bit radar seeker block in `TRK` with a target estimate, using that
block's target estimate point. The point is matched against valid aircraft
sorties, excluding the launching aircraft, with each candidate position linearly
interpolated across a gap of at most 1500 ms. A match requires an error of at most
150 m and the second-nearest candidate more than 200 m farther away. Two
consecutive matches to the same target, no more than 1 s apart, are required
before `LockedTarget` is written. Any break in the same-target match, including
lost lock, ambiguity, or timeout, clears the reference (`LockedTarget=0` with
`WT_SeekerTargetSource` cleared); an ended target sortie expires it as well.
`WT_SeekerTargetSource=TrackEstimate` records that the target is inferred from the
track estimate; no target UID is decoded directly from WeaponSync. Existing
`RadarMode`, `LockedTargetMode`, and raw `LockedTargetRange` handling is unchanged.

Revision `0x00018C37` also carries optical and short radar layouts. The decoder
checks the family, length and line-of-sight vector. Two 575-bit layouts place the
vector at different offsets, and 607 bits can describe either optical or radar
data. Optical AAMs are classified as IR. Optical AGMs retain `Optical` because
the layout alone cannot distinguish TV from IIR. These optical and short radar
layouts provide no verified lock bit, so their state stays `N/A`.

The pinned sensor catalogue covers 1,373 model names/aliases and 317 sensor
definitions. Sensor slots retain RWR placeholders. Transceiver, scan-pattern,
and signal arrays retain original asset order. Six ambiguous model aliases
are excluded. IR/optical/passive transceivers are not reported as active radar.
One supported radar is selected deterministically when several are present.
Unknown state, a changed slot, and unavailable records clear previous values.
No scan range is invented, and optional beamwidth properties require explicit
data; the embedded table currently does not supply native beamwidths.

The legacy runtime wire layout is preserved. Captured tracking samples establish
the antenna angles as `Unk4`/`Unk5`, with right-positive azimuth and up-positive
elevation. In 87 paired F-2A ADTW samples from `#2026.09.17 13.50.59.wrpl`, median
differences from independently computed target geometry were approximately
0.063 and 0.048 degrees. This is sample validation, not universal format coverage.

## Model association

The exporter can use the exact parent entity's ammunition snapshot and consistent
seeker-kind evidence to narrow explicit model aliases. A unique high-confidence
candidate is required; unrecognized positive-count stores prevent false uniqueness.
Mixed candidates, conflicting evidence, and weak aliases do not assign a model.
Existing identities are retained. Same-replay propagation is restricted by exact
owner, generation, weapon ID, template, and weapon kind; no launch order, nearest
object, or global numeric weapon-ID mapping is used.

An otherwise unresolved air-launched missile can use
`WT_MissileModelSource=OwnerWeaponRef` with `WT_MissileModelConfidence=high`.
`WT_WeaponRef` records the raw reference in decimal and `WT_WeaponSlot` the physical station.
The exporter follows the exact owner entity to the sortie's actual named preset
or custom BLK, resolves its `WeaponSlot.index` and preset name, and expands only
the weapons actually mounted. Each trigger list is ordered by `Weapon.order`,
falling back to `WeaponSlot.order`; when both are absent, the order is treated
as unverified. The high 16 bits of the weapon reference select the trigger
(8 for air-to-air, 7 for air-to-ground), and the low 16 bits index the ordered
list for that trigger. This index differs from the physical slot number and
the CSV `WeaponID`. Direct kill reports and existing exact model evidence take
priority. Missing preset, slot, alias or verified order, an out-of-range index,
or conflicting evidence retains the existing fallback and assigns no new
model. Ground-fired missiles and launchers are excluded. The versioned mount
tables are embedded, so export stays single-file and needs no game directory.

For unresolved IR AAMs, consistent observations at two or more distinct times
can narrow the loadout or complete carrier options by navigation capability
(`direct`, `IOG`, `IOG+DL`). A unique match carries `Inferred` confidence and
a source ending in `+IRLayout`. This does not measure live data-link activity,
GNSS use or lock status. Shared families remain visible when a variant is ambiguous.

## Sources and rebuilding

Edit [`cmd/acmi/data/radar_mode_labels.json`](../cmd/acmi/data/radar_mode_labels.json)
to change radar mode display names, then rebuild the EXE and re-export. This
123-entry display table is independent of the sensor catalogue. Unmapped names
fall back to their original ID. Labels omit the `Radar` prefix and `(mprf)`/`(hprf)` transceiver suffixes;
the original transceiver remains available in `WT_RadarTransceiver`.

- [WT Knowledge Docs: per-tick state](https://furro404.github.io/WT_KNOWLEDGE_DOCS/03-replays/#24-per-tick-unit-state)
- [Tacview official ACMI specification](https://raia-software-inc.gitbook.io/tacview/technical-documentation/acmi-telemetry-file-format)
- [War-Thunder-Datamine, pinned source](https://github.com/gszabi99/War-Thunder-Datamine/tree/3acfb7c4b6c7b0ca2b7b62928819c5145e095081)

The static catalogue is embedded, so normal builds and runtime need no network
or Datamine checkout. To explicitly regenerate it, run from the source repository root:

```powershell
python tools/radar-modes/build_radar_modes.py
python -m unittest discover -s tools/radar-modes -p "test_*.py"
```

Regeneration downloads the pinned inputs and preserves their ordering. A changed
game asset version can change index meanings; successful bounds checks alone
do not prove that a different asset revision is compatible.
