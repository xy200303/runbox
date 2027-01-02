// Pure POSIX command rendering. No shell is executed by the management service.
export interface JoinOptions {
  mode: 'package' | 'docker' | 'native'
  endpoint: string
  name: string
  image: 'full' | 'minimal' | 'toolbox'
  port: number
  memory: number
  cpus: number
  pids: number
}

export function origin(value: string): string {
  if (!/^https:\/\/(?:[a-zA-Z0-9.-]+|\[[0-9a-fA-F:]+\])(?::[0-9]{1,5})?\/?$/.test(value))
    throw new Error('https')
  const parsed = new URL(value)
  const name = parsed.hostname
  if (
    parsed.port === '0' ||
    name === '[::]' ||
    name === '0.0.0.0' ||
    name.length > 253 ||
    (!name.startsWith('[') &&
      name.split('.').some((part) => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(part)))
  )
    throw new Error('https')
  return parsed.origin
}

function quote(value: string) {
  if (!/^[!-~]{1,512}$/.test(value)) throw new Error('token')
  return "'" + value.replaceAll("'", "'\\''") + "'"
}

export function command(controller: string, version: string, opts: JoinOptions, token?: string) {
  const url = origin(controller)
  const worker = opts.endpoint ? origin(opts.endpoint) : ''
  if (worker === url) throw new Error('same')
  const secret = token === undefined ? '' : 'RUNBOX_JOIN_TOKEN=' + quote(token) + ' '
  const address = worker ? 'RUNBOX_ADVERTISE_URL=' + worker : 'RUNBOX_ADVERTISE_URL'
  const base = 'RUNBOX_CONTROLLER_URL=' + url
  const separator = ' \\\n  '
  if (opts.mode === 'package') {
    return [
      'runbox join ' + url,
      '--token ' + (token === undefined ? '"$RUNBOX_JOIN_TOKEN"' : quote(token)),
      '--advertise ' + (worker || '"$RUNBOX_ADVERTISE_URL"'),
      '--restart',
    ].join(separator)
  }
  if (opts.mode === 'native') {
    return [
      base,
      ...(worker ? [address] : []),
      ...(secret ? [secret.trim()] : []),
      'RUNBOX_ROOT=/workspace',
      'runboxd --role=worker',
    ].join(separator)
  }
  if (
    opts.mode !== 'docker' ||
    !['full', 'minimal', 'toolbox'].includes(opts.image) ||
    !/^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,62}$/.test(opts.name)
  )
    throw new Error('name')
  const { name, port, memory, cpus, pids } = opts
  if (
    ![port, memory, pids].every(Number.isSafeInteger) ||
    port < 1 ||
    port > 65535 ||
    memory < 1 ||
    pids < 1 ||
    !Number.isFinite(cpus) ||
    cpus <= 0
  )
    throw new Error('resources')
  const tag =
    version === 'dev'
      ? 'dev'
      : /^v?\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/.test(version)
        ? 'v' + version.replace(/^v/, '')
        : null
  if (!tag) throw new Error('version')
  const image =
    (tag === 'dev' ? 'runbox:' : 'xy200303/runbox:') +
    tag +
    (opts.image === 'full' ? '' : '-' + opts.image)
  return [
    secret + 'docker run -d --name ' + name,
    '--restart unless-stopped --read-only --tmpfs /tmp:rw,exec,nosuid,size=1g',
    '--cap-drop ALL --cap-add CHOWN --cap-add FOWNER --cap-add SETUID',
    '--cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL',
    '--security-opt no-new-privileges:true --memory ' +
      memory +
      'm --cpus ' +
      cpus +
      ' --pids-limit ' +
      pids,
    '-p 127.0.0.1:' + port + ':8099 -v ' + name + '-data:/workspace',
    '-e RUNBOX_ROOT=/workspace -e RUNBOX_JOIN_TOKEN',
    '-e ' + base,
    '-e ' + address,
    image + ' --role=worker',
  ].join(separator)
}
