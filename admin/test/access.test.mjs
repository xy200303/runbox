import test from 'node:test'
import assert from 'node:assert/strict'
import { groupForm, grantGroups, grantPayload } from '../src/features/access/forms.ts'

test('editing a group never populates a new group form', () => {
  const before = groupForm({ name: 'a', network_none: true, memory_mb: 128 }, true)
  assert.equal(before.network_mode, 'none')
  assert.equal(before.issueToken, false)
  const after = groupForm(undefined, true)
  assert.equal(after.memory_mb, '')
  assert.equal(after.name, '')
  assert.equal(after.issueToken, true)
  assert.equal(groupForm(undefined, false).issueToken, false)
})

test('switching role only grants wildcard to superadmin', () => {
  const selected = ['blue']
  assert.deepEqual(grantPayload(' x ', 'superadmin', selected), {
    label: 'x',
    role: 'superadmin',
    groups: ['*'],
  })
  assert.deepEqual(grantPayload('x', 'group_runner', selected).groups, ['blue'])
  assert.deepEqual(grantPayload('x', 'group_viewer', ['*', 'blue']).groups, ['blue'])
})

test('new grants follow active group and edits keep explicit group bindings', () => {
  const names = ['blue', 'green']
  assert.deepEqual(grantGroups(undefined, 'green', names), ['green'])
  assert.deepEqual(grantGroups({ groups: ['*'] }, 'blue', names), ['blue'])
  assert.deepEqual(grantGroups({ groups: ['green'] }, 'blue', names), ['green'])
})
