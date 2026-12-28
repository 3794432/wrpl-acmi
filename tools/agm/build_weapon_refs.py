#!/usr/bin/env python3
"""Build the offline WeaponRef index after build_carrier_catalog.py.

Pass the same verified --cache DIR with tree.json. Use --fetch to download
missing inputs. Output only slot identifiers, ordering and weapon aliases.
"""
import argparse
import csv
import io
import json
from pathlib import Path, PurePosixPath

from build_catalog import COMMIT, LANG, blob_sha, download
from build_carrier_catalog import PREFIX, ROOT, asset_path

TRIGGERS = {'aam': 8, 'atgm': 7, 'agm': 7}


def items(value):
    return value if isinstance(value, list) else [value] if value else []


def weapons(block):
    for key in ('Weapon', 'weapon'):
        yield from items(block.get(key))


def resolve_leaf(path, read):
    seen = set()
    while '/weapons/containers/' in path:
        if path in seen or len(seen) >= 8:
            return ''
        seen.add(path)
        container = read(path)
        if not container.get('container'):
            return ''
        path = asset_path(container.get('blk'))
    return path


def selected_slots(block):
    result = []
    for entry in weapons(block):
        if 'slot' in entry and 'preset' in entry:
            result.append({'slot': entry['slot'], 'preset': entry['preset']})
        elif entry.get('trigger') in TRIGGERS:
            # Direct weapon blocks need a different numbering scheme.
            return None
    return result


def build_profile(fm, read, alias):
    slots = {}
    for slot in items(fm['WeaponSlots']['WeaponSlot']):
        index = slot['index']
        if index in slots:
            return None
        presets = slots[index] = {}
        ambiguous = set()
        for preset in items(slot.get('WeaponPreset')):
            name = preset['name']
            # Keep empty presets too. An unknown selection must invalidate
            # the lookup rather than silently renumber later launchers.
            stores = []
            for w in weapons(preset):
                trigger = TRIGGERS.get(w.get('trigger'))
                if not trigger:
                    continue
                if not w.get('blk') or not w.get('emitter'):
                    return None
                order = w.get('order', slot.get('order', -1))
                leaf = resolve_leaf(asset_path(w['blk']), read)
                # Keep unresolved launchers in the index as placeholders.
                stores.append({'order': order, 'trigger': trigger, 'key': alias(leaf, trigger)})
            if name in presets and presets[name] != stores:
                ambiguous.add(name)
            presets[name] = stores
        for name in ambiguous:
            del presets[name]

    # Only include planes whose common and modification-selected weapons
    # cannot change the numbering of AAM/AGM stations.
    common = [fm.get('commonWeapons', {})]
    for mod in fm.get('modifications', {}).values():
        if isinstance(mod, dict):
            common.append(mod.get('effects', {}).get('commonWeapons', {}))
    for block in common:
        selected = selected_slots(block)
        if selected is None or any(slots.get(x['slot'], {}).get(x['preset']) != [] for x in selected):
            return None
    named = {}
    for option in items(fm.get('weapon_presets', {}).get('preset')):
        if not option.get('blk'):
            continue
        selected = selected_slots(read(asset_path(option['blk'])))
        if selected:
            name = option['name']
            if name in named and named[name] != selected:
                return None
            named[name] = selected
    return {'slots': slots, 'named': named}


def main():
    data = ROOT / 'cmd/acmi/data'
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--cache', type=Path, required=True)
    parser.add_argument('--out', type=Path, default=data / 'weapon_refs.json')
    parser.add_argument('--fetch', action='store_true')
    args = parser.parse_args()
    tree = json.loads((args.cache / 'tree.json').read_bytes())
    carriers = json.loads((data / 'missile_carriers.json').read_bytes())
    if tree['sha'] != COMMIT or carriers['commit'] != COMMIT:
        raise ValueError('inconsistent Datamine revisions')
    entries = {row['path']: row['sha'] for row in tree['tree'] if row['type'] == 'blob'}

    def verified(path):
        sha = entries[path]
        target = args.cache / path.replace('/', '__')
        if not target.exists() and args.fetch:
            target.write_bytes(download(path, sha))
        raw = target.read_bytes()
        if blob_sha(raw) != sha:
            raise ValueError('unexpected blob hash: ' + path)
        return raw

    def read(path):
        return json.loads(verified(path))

    lang = csv.reader(io.StringIO(verified(LANG).decode('utf-8-sig')), delimiter=';')
    labels = {r[0]: r[1] for r in lang if len(r) > 1 and r[0].endswith('/short')}
    bombs = {}

    def alias(leaf, trigger):
        key = PurePosixPath(leaf).stem
        if '/weapons/rocketguns/' in leaf:
            return key
        if trigger == 7 and '/weapons/bombguns/' in leaf and leaf in entries:
            label = labels.get('weapons/' + key + '/short')
            if label:
                bombs[key] = label
                return key
        return ''

    aircraft = {}
    for name in sorted(carriers['carriers']):
        profile = build_profile(read(PREFIX + name + '.blkx'), read, alias)
        if profile:
            aircraft[name] = profile
    # One line per plane keeps generated diffs local.
    def encode(obj):
        return json.dumps(obj, ensure_ascii=False, sort_keys=True, separators=(',', ':'))

    rows = [encode(name) + ':' + encode(row) for name, row in aircraft.items()]
    result = '{"schema":1,"commit":' + encode(COMMIT) + ',"bombs":' + encode(bombs)
    result += ',"aircraft":{\n' + ',\n'.join(rows) + '\n}}\n'
    args.out.write_bytes(result.encode('utf8'))
    print(f'{len(aircraft)} aircraft, {sum(len(a["named"]) for a in aircraft.values())} named presets, '
          f'{len(bombs)} guided bomb names')


if __name__ == '__main__':
    main()
