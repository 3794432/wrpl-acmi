import unittest

from build_weapon_refs import build_profile, resolve_leaf


class WeaponRefTests(unittest.TestCase):
    def setUp(self):
        self.store = {'trigger': 'aam', 'emitter': 'pylon', 'bullets': 2,
                      'blk': 'gamedata/weapons/rocketguns/test.blk'}
        self.presets = [{'name': 'pair', 'Weapon': [
            dict(self.store, order=2), dict(self.store, trigger='atgm')]},
            {'name': 'empty', 'Weapon': {'trigger': 'cannon'}}]
        self.fm = {'WeaponSlots': {'WeaponSlot': {
            'index': 4, 'order': 7, 'WeaponPreset': self.presets}},
            'weapon_presets': {'preset': {'name': 'stock', 'blk': 'stock.blk'}}}

    def profile(self):
        files = {'stock.blkx': {'Weapon': {'slot': 4, 'preset': 'pair'}}}
        return build_profile(self.fm, files.__getitem__, lambda path, role: path.split('/')[-1])

    def test_order_and_round_count(self):
        result = self.profile()
        self.assertEqual(result['slots'][4]['pair'], [
            {'trigger': 8, 'order': 2, 'key': 'test.blkx'},
            {'trigger': 7, 'order': 7, 'key': 'test.blkx'}])
        self.assertEqual(result['slots'][4]['empty'], [])
        self.assertEqual(result['named']['stock'], [{'slot': 4, 'preset': 'pair'}])

    def test_duplicate_and_conflicting_presets(self):
        self.presets.append(dict(self.presets[0]))
        self.assertIn('pair', self.profile()['slots'][4])
        self.presets.append({'name': 'pair', 'Weapon': self.store})
        self.assertEqual(self.profile()['slots'][4], {'empty': []})

    def test_reject_modification_that_changes_indices(self):
        self.fm['modifications'] = {'extra': {'effects': {
            'commonWeapons': {'Weapon': {'slot': 4, 'preset': 'pair'}}}}}
        self.assertIsNone(self.profile())

    def test_container_and_cycle(self):
        rack = 'aces.vromfs.bin_u/gamedata/weapons/containers/rack.blkx'
        leaf = 'aces.vromfs.bin_u/gamedata/weapons/bombguns/guided.blkx'
        values = {rack: {'container': True, 'blk': leaf}}
        self.assertEqual(resolve_leaf(rack, values.__getitem__), leaf)
        values[rack]['blk'] = rack
        self.assertEqual(resolve_leaf(rack, values.__getitem__), '')
