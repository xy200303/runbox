import test from 'node:test'
import assert from 'node:assert/strict'
import { command, origin } from '../src/features/cluster/join.ts'

const controller = 'https://controller.example'
const opts = {
  mode: 'docker',
  name: 'worker-37',
  endpoint: 'https://node.example:443',
  port: 8099,
  image: 'full',
  memory: 2048,
  cpus: 2,
  pids: 256,
}

test('trusted image variants, distinct volume and literal credential', () => {
  for (const variant of ['full', 'minimal', 'toolbox']) {
    const cmd = command(controller, '0.5.0', { ...opts, image: variant }, "alpha'beta")
    assert.ok(cmd.startsWith("RUNBOX_JOIN_TOKEN='alpha'\\''beta' docker run"))
    assert.ok(
      cmd.endsWith(
        'xy200303/runbox:v0.5.0' + (variant === 'full' ? '' : '-' + variant) + ' --role=worker'
      )
    )
    assert.ok(cmd.includes('worker-37-data:/workspace'))
    assert.ok(cmd.includes('RUNBOX_CONTROLLER_URL=https://controller.example'))
    assert.ok(cmd.includes('RUNBOX_ADVERTISE_URL=https://node.example '))
    assert.doesNotMatch(cmd, /ADMIN|DB_DSN|JOIN_KEY|RUNBOX_TOKEN|TOKEN_FILE/)
  }
})
test('orchestrator supplies values when they are omitted', () => {
  const cmd = command(controller, 'v0.4.1', { ...opts, endpoint: '' })
  assert.match(cmd, /-e RUNBOX_JOIN_TOKEN /)
  assert.match(cmd, /-e RUNBOX_ADVERTISE_URL /)
  assert.doesNotMatch(cmd, /RUNBOX_JOIN_TOKEN=|RUNBOX_ADVERTISE_URL=/)
  const exec = command(controller, 'dev', { ...opts, endpoint: '', mode: 'native' })
  assert.ok(exec.endsWith('runboxd --role=worker'))
  assert.doesNotMatch(exec, /docker|RUNBOX_JOIN_TOKEN|RUNBOX_ADVERTISE_URL/)
  const pkg = command(controller, '0.5.0', { ...opts, mode: 'package' }, "tok'1")
  assert.ok(pkg.startsWith('runbox join https://controller.example'))
  assert.ok(pkg.includes("--token 'tok'\\''1'"))
  assert.ok(pkg.includes('--advertise https://node.example'))
  assert.ok(pkg.endsWith('--restart'))
})
test('reject ambiguous endpoints and invalid deployment arguments', () => {
  for (const value of [
    'http://node',
    'https://u@h',
    'https://bad host',
    'https://node:65536',
    'https://host:0',
    'https://node/dir',
    'https://node?x',
    'https://node#fragment',
    'https://-node',
    'https://[::]',
  ]) {
    assert.throws(() => origin(value))
  }
  for (const bad of [
    { endpoint: controller },
    { name: 'two words' },
    { port: 0 },
    { cpus: NaN },
    { memory: -1 },
    { pids: 1.5 },
    { image: 'unknown' },
  ]) {
    assert.throws(() => command(controller, '0.4.1', { ...opts, ...bad }))
  }
  assert.throws(() => command(controller, 'wrong version', opts))
})
