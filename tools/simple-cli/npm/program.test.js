const assert = require('node:assert/strict')
const { Buffer } = require('node:buffer')
const { createHash } = require('node:crypto')
const path = require('node:path')
const { test } = require('node:test')
const { assetName, ensureProgram, packedByRelease, parseChecksums } = require('./program')

const DIRECTORY = path.join('package', 'bin')
const CHECKSUMS_FILE = path.join('package', 'simple-cli-checksums.txt')
const PROGRAM = Buffer.from('the program')

function sha256(bytes) {
  return createHash('sha256').update(bytes).digest('hex')
}

// The checksums a release publishes, for the two machines it is built for.
const CHECKSUMS = [
  `${sha256(PROGRAM)}  simple-cli-darwin-arm64`,
  `${sha256(PROGRAM)}  simple-cli-windows-amd64.exe`,
  '',
].join('\n')

// A disk that is a list of files, so no test touches the real one.
function fakeDisk(files = {}, failing = {}) {
  const stored = new Map(Object.entries(files))
  const modes = new Map()

  function attempt(operation) {
    if (failing[operation])
      throw new Error(failing[operation])
  }

  return {
    chmodSync(file, mode) {
      modes.set(file, mode)
    },
    existsSync: file => stored.has(file),
    mkdirSync() {
      attempt('mkdirSync')
    },
    modes,
    readFileSync: file => stored.get(file),
    renameSync(from, to) {
      attempt('renameSync')
      modes.set(to, modes.get(from))
      modes.delete(from)
      stored.set(to, stored.get(from))
      stored.delete(from)
    },
    rmSync(file) {
      stored.delete(file)
    },
    stored,
    writeFileSync(file, bytes) {
      stored.set(file, bytes)
    },
  }
}

// What a server answers with: its status, and the file in the pieces it
// arrives in.
function answer(chunks, status = 200) {
  async function* pieces() {
    yield* chunks
  }

  const body = pieces()
  body.cancel = async () => {
    body.cancelled = true
  }

  return { body, ok: status === 200, status }
}

// A server that answers every address the same way, and remembers what was
// asked of it.
function fakeServer({ chunks = [PROGRAM], failure, status = 200 } = {}) {
  const answers = []
  const asked = []

  async function fetch(url) {
    asked.push(url)
    if (failure)
      throw failure

    answers.push(answer(chunks, status))

    return answers.at(-1)
  }

  return { answers, asked, fetch }
}

function options(overrides = {}) {
  return {
    arch: 'arm64',
    checksumsFile: CHECKSUMS_FILE,
    directory: DIRECTORY,
    env: {},
    fetch: fakeServer().fetch,
    fs: fakeDisk({ [CHECKSUMS_FILE]: CHECKSUMS }),
    log() {},
    platform: 'darwin',
    version: '2.7.0',
    ...overrides,
  }
}

test('assetName names a program the way the release does', () => {
  const cases = [
    { arch: 'arm64', platform: 'darwin', want: 'simple-cli-darwin-arm64' },
    { arch: 'x64', platform: 'darwin', want: 'simple-cli-darwin-amd64' },
    { arch: 'x64', platform: 'win32', want: 'simple-cli-windows-amd64.exe' },
    { arch: 'ia32', platform: 'win32', want: 'simple-cli-windows-386.exe' },
    { arch: 'x64', platform: 'linux', want: 'simple-cli-linux-amd64' },
    { arch: 'arm64', platform: 'linux', want: 'simple-cli-linux-arm64' },
    { arch: 'riscv64', platform: 'freebsd', want: 'simple-cli-freebsd-riscv64' },
  ]

  for (const { arch, platform, want } of cases)
    assert.equal(assetName(platform, arch), want)
})

test('parseChecksums reads what sha256sum prints', () => {
  const cases = [
    { name: 'nothing', text: '', want: {} },
    { name: 'one file', text: 'ABC  one\n', want: { one: 'abc' } },
    { name: 'a file read as binary', text: 'abc *one\n', want: { one: 'abc' } },
    { name: 'Windows line endings and a blank line', text: 'abc  one\r\n\r\ndef  two\r\n', want: { one: 'abc', two: 'def' } },
    { name: 'a line that is not a checksum and a name', text: 'only\nabc  one\na b c\n', want: { one: 'abc' } },
  ]

  for (const { name, text, want } of cases)
    assert.deepEqual(Object.fromEntries(parseChecksums(text)), want, name)
})

test('packedByRelease tells a released package from a checkout', () => {
  assert.equal(packedByRelease(options()), true)
  assert.equal(packedByRelease(options({ fs: fakeDisk() })), false)
})

test('ensureProgram downloads the program for this machine and keeps it', async () => {
  const cases = [
    {
      name: 'macOS on Apple silicon',
      program: path.join(DIRECTORY, 'simple'),
      url: 'https://github.com/simple-platform/simple-tools/releases/download/v2.7.0-simple-cli/simple-cli-darwin-arm64',
    },
    {
      arch: 'x64',
      name: 'Windows on x64',
      platform: 'win32',
      program: path.join(DIRECTORY, 'simple.exe'),
      url: 'https://github.com/simple-platform/simple-tools/releases/download/v2.7.0-simple-cli/simple-cli-windows-amd64.exe',
    },
    {
      env: { SIMPLE_CLI_DOWNLOAD_URL: 'http://mirror.test/files' },
      name: 'from somewhere else',
      program: path.join(DIRECTORY, 'simple'),
      url: 'http://mirror.test/files/simple-cli-darwin-arm64',
    },
  ]

  for (const { name, program, url, ...overrides } of cases) {
    const server = fakeServer()
    const said = []
    const given = options({ fetch: server.fetch, log: message => said.push(message), ...overrides })

    assert.equal(await ensureProgram(given), program, name)

    assert.deepEqual(server.asked, [url], name)
    assert.deepEqual(given.fs.stored.get(program), PROGRAM, name)
    assert.equal(given.fs.modes.get(program), 0o755, name)
    assert.deepEqual([...given.fs.stored.keys()].sort(), [CHECKSUMS_FILE, program].sort(), name)
    assert.equal(said.length, 1, name)
  }
})

test('ensureProgram runs a program that is there, whatever it is', async () => {
  const program = path.join(DIRECTORY, 'simple')
  const cases = [
    { files: { [CHECKSUMS_FILE]: CHECKSUMS, [program]: Buffer.from('a newer program') }, name: 'a program `simple version update` put there' },
    { files: { [program]: Buffer.from('a built program') }, name: 'a program built in a checkout' },
  ]

  for (const { files, name } of cases) {
    const server = fakeServer()
    const before = { ...files }
    const given = options({ fetch: server.fetch, fs: fakeDisk(files) })

    assert.equal(await ensureProgram(given), program, name)

    assert.deepEqual(server.asked, [], name)
    assert.deepEqual(Object.fromEntries(given.fs.stored), before, name)
  }
})

test('ensureProgram refuses, and leaves nothing behind', async () => {
  const cases = [
    {
      name: 'a download that does not match its checksum',
      overrides: { fetch: fakeServer({ chunks: [Buffer.from('another program')] }).fetch },
      want: /^The downloaded simple-cli-darwin-arm64 does not match the checksum this package was published with\. Nothing was installed\.$/,
    },
    {
      name: 'a machine the CLI is not released for',
      overrides: { arch: 'x64', platform: 'linux' },
      want: /^The Simple CLI is not released for this machine \(linux-amd64\)\. It is released for: darwin-arm64, windows-amd64\. To build it from source, see https:/,
    },
    {
      name: 'a checkout with no program built',
      overrides: { fs: fakeDisk() },
      want: /was not packed by a release/,
    },
    {
      name: 'a release that does not have the file',
      overrides: { fetch: fakeServer({ status: 404 }).fetch },
      want: /^Could not download https:.*simple-cli-darwin-arm64: the server answered 404\.$/,
    },
    {
      name: 'an answer that is not the file and has no body',
      overrides: { fetch: async () => ({ body: null, ok: false, status: 304 }) },
      want: /^Could not download https:.*simple-cli-darwin-arm64: the server answered 304\.$/,
    },
    {
      name: 'an answer that never ends',
      // A piece that only claims its size, so the test holds no such file.
      overrides: { fetch: fakeServer({ chunks: [PROGRAM, { length: 512 * 1024 * 1024 }] }).fetch },
      want: /^Could not download https:.*: the answer is larger than 536870912 bytes\.$/,
    },
    {
      name: 'a network that is down',
      overrides: { fetch: fakeServer({ failure: new TypeError('fetch failed', { cause: new Error('getaddrinfo ENOTFOUND github.com') }) }).fetch },
      want: /^Could not download https:.*: getaddrinfo ENOTFOUND github\.com\.$/,
    },
    {
      name: 'a proxy that Node was not told to use',
      overrides: { env: { https_proxy: 'http://proxy.test' }, fetch: fakeServer({ failure: new TypeError('fetch failed') }).fetch },
      want: /: fetch failed\. This machine names a proxy in https_proxy, and Node uses it only when NODE_USE_ENV_PROXY=1 is set as well, on Node 24 or newer\.$/,
    },
    {
      name: 'a proxy that Node was told to use',
      overrides: { env: { HTTPS_PROXY: 'http://proxy.test', NODE_USE_ENV_PROXY: '1' }, fetch: fakeServer({ failure: new TypeError('fetch failed') }).fetch },
      want: /: fetch failed\.$/,
    },
    {
      name: 'a folder that cannot be written to',
      overrides: { fs: fakeDisk({ [CHECKSUMS_FILE]: CHECKSUMS }, { mkdirSync: 'EACCES: permission denied' }) },
      want: /^Could not save the program in .*: EACCES: permission denied$/,
    },
  ]

  for (const { name, overrides, want } of cases) {
    const given = options(overrides)
    const before = [...given.fs.stored.keys()]

    await assert.rejects(ensureProgram(given), { message: want }, name)

    assert.deepEqual([...given.fs.stored.keys()], before, name)
  }
})

test('ensureProgram lets go of an answer it will not read', async () => {
  const server = fakeServer({ status: 404 })

  await assert.rejects(ensureProgram(options({ fetch: server.fetch })), { message: /the server answered 404/ })

  assert.equal(server.answers[0].body.cancelled, true)
})

test('ensureProgram keeps the program another first run put there', async () => {
  const program = path.join(DIRECTORY, 'simple')
  const theirs = Buffer.from('the program the other run left, updated since')

  const cases = [
    {
      // Nothing is written: the other run's program is found before this
      // one saves its own.
      name: 'the other run finishes while this one downloads',
      prepare(disk) {
        return {
          fetch: async () => {
            disk.stored.set(program, theirs)

            return answer([PROGRAM])
          },
        }
      },
    },
    {
      // Windows will not rename over a program that is running.
      name: 'the other run finishes, and starts its program, as this one saves its own',
      prepare(disk) {
        disk.renameSync = () => {
          disk.stored.set(program, theirs)
          throw new Error('EPERM: operation not permitted')
        }

        return {}
      },
    },
  ]

  for (const { name, prepare } of cases) {
    const disk = fakeDisk({ [CHECKSUMS_FILE]: CHECKSUMS })

    assert.equal(await ensureProgram(options({ fs: disk, ...prepare(disk) })), program, name)

    assert.deepEqual(disk.stored.get(program), theirs, name)
    assert.deepEqual([...disk.stored.keys()].sort(), [CHECKSUMS_FILE, program].sort(), name)
  }
})
