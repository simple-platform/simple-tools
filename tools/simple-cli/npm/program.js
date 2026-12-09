// THE PROGRAM IS NOT IN THE NPM PACKAGE. The package carries a launcher and
// the SHA-256 of each program its release was published with. The program for
// this machine is downloaded from that release the first time it is needed,
// checked against that SHA-256, and kept in the package's own folder.
//
// THE CHECKSUMS COME WITH THE PACKAGE, NOT FROM THE RELEASE. The release
// workflow copies them in when it packs the package, so npm vouches for them
// the way it vouches for this file. A program that was changed on the release
// page afterwards no longer matches them, and is refused.
//
// THE PROGRAM IS KEPT, NOT PINNED. `simple version update` replaces the
// program where it is, and that works for a copy installed from npm too. So a
// program that is here is run as it is, whatever its version: nothing here
// puts back the version the package was published with. Installing the
// package again from npm does that.

const { Buffer } = require('node:buffer')
const { createHash, randomUUID } = require('node:crypto')
const nodeFs = require('node:fs')
const path = require('node:path')
const process = require('node:process')

const REPOSITORY = 'https://github.com/simple-platform/simple-tools'
const PACKAGE_ROOT = path.join(__dirname, '..')

// The download is given as long as `simple version update` gives its own, and
// as much room: the CLI is tens of megabytes, and an answer that never ends
// must not fill the machine's memory.
const DOWNLOAD_LIMIT_MS = 10 * 60 * 1000
const DOWNLOAD_LIMIT_BYTES = 512 * 1024 * 1024

// GO'S NAMES, WHERE NODE'S DIFFER. The release workflow names each program
// `simple-cli-<os>-<processor>` the way Go names the two, with `.exe` on
// Windows. The installer and the CLI's own update work the name out the same
// way, so a machine added to the release needs nothing added here.
const GO_OS = { win32: 'windows' }
const GO_ARCH = { ia32: '386', x64: 'amd64' }

function assetName(platform, arch) {
  const name = `simple-cli-${GO_OS[platform] ?? platform}-${GO_ARCH[arch] ?? arch}`

  return platform === 'win32' ? `${name}.exe` : name
}

// A machine as a release's file names it: `darwin-arm64`.
function machineOf(asset) {
  return asset.replace(/^simple-cli-|\.exe$/g, '')
}

// What `sha256sum` prints: on each line a checksum, then the file's name,
// which that tool marks with a star when it read the file as binary.
function parseChecksums(text) {
  const sums = new Map()

  for (const line of text.split('\n')) {
    const fields = line.trim().split(/\s+/)
    if (fields.length === 2)
      sums.set(fields[1].replace(/^\*/, ''), fields[0].toLowerCase())
  }

  return sums
}

// What the launcher works with. A test hands in its own.
function defaults() {
  return {
    arch: process.arch,
    checksumsFile: path.join(PACKAGE_ROOT, 'simple-cli-checksums.txt'),
    directory: path.join(PACKAGE_ROOT, 'bin'),
    env: process.env,
    fetch: globalThis.fetch,
    fs: nodeFs,
    log: message => process.stderr.write(`${message}\n`),
    platform: process.platform,
    version: require('../package.json').version,
  }
}

// A package that a release packed carries the checksums. A checkout of the
// repository does not: there the program is built, not downloaded.
function packedByRelease(options = {}) {
  const { checksumsFile, fs } = { ...defaults(), ...options }

  return fs.existsSync(checksumsFile)
}

// Answers with the path of the program for this machine, and downloads the
// program first when it is not there.
async function ensureProgram(options = {}) {
  const { arch, checksumsFile, directory, env, fetch, fs, log, platform, version } = { ...defaults(), ...options }

  const program = path.join(directory, platform === 'win32' ? 'simple.exe' : 'simple')
  if (fs.existsSync(program))
    return program

  if (!fs.existsSync(checksumsFile))
    throw new Error(`There is no program at ${program}, and this copy of the package was not packed by a release, so it has none to download. In a checkout of the repository, build it with "pnpm build".`)

  const asset = assetName(platform, arch)
  const sums = parseChecksums(fs.readFileSync(checksumsFile, 'utf8'))
  const expected = sums.get(asset)
  if (!expected) {
    const released = [...sums.keys()].map(machineOf).join(', ')
    throw new Error(`The Simple CLI is not released for this machine (${machineOf(asset)}). It is released for: ${released}. To build it from source, see ${REPOSITORY}/tree/main/tools/simple-cli#install-from-source`)
  }

  // THE DOWNLOAD CAN BE POINTED SOMEWHERE ELSE, at a folder that holds the
  // release's files under the names the release gives them. The release
  // workflow does that to install a package before its release exists, and a
  // company that keeps its own copy of the files can. It does not change what
  // is accepted: the checksum decides that, wherever the file came from.
  const from = env.SIMPLE_CLI_DOWNLOAD_URL || `${REPOSITORY}/releases/download/v${version}-simple-cli`

  // Said on the error stream, so a command whose output a program reads
  // still prints only its own.
  log(`Downloading simple ${version} for ${machineOf(asset)}...`)
  const bytes = await download(fetch, `${from}/${asset}`, env)

  if (createHash('sha256').update(bytes).digest('hex') !== expected)
    throw new Error(`The downloaded ${asset} does not match the checksum this package was published with. Nothing was installed.`)

  return place(fs, bytes, directory, program)
}

async function download(fetch, url, env) {
  try {
    const response = await fetch(url, { signal: AbortSignal.timeout(DOWNLOAD_LIMIT_MS) })
    if (!response.ok) {
      // The rest of an answer that will not be read is let go, so nothing
      // keeps waiting for it. Some answers have no rest: a 304 has no body.
      await response.body?.cancel()
      throw new Error(`the server answered ${response.status}`)
    }

    const chunks = []
    let size = 0
    for await (const chunk of response.body) {
      size += chunk.length
      if (size > DOWNLOAD_LIMIT_BYTES)
        throw new Error(`the answer is larger than ${DOWNLOAD_LIMIT_BYTES} bytes`)

      chunks.push(chunk)
    }

    return Buffer.concat(chunks)
  }
  catch (error) {
    // Node says only "fetch failed", and keeps the reason one level down.
    throw new Error(`Could not download ${url}: ${error.cause?.message || error.message}.${proxyAdvice(env)}`)
  }
}

// NODE USES A PROXY NAMED IN THE ENVIRONMENT ONLY WHEN IT IS TOLD TO. curl
// and the CLI's own update use one unasked, so a machine that reaches GitHub
// through a proxy can fail here and nowhere else. A Node older than 24 may not
// have the setting at all, so the advice names the version it was seen in.
function proxyAdvice(env) {
  const named = ['HTTPS_PROXY', 'https_proxy'].find(name => env[name])
  if (!named || env.NODE_USE_ENV_PROXY)
    return ''

  return ` This machine names a proxy in ${named}, and Node uses it only when NODE_USE_ENV_PROXY=1 is set as well, on Node 24 or newer.`
}

// THE PROGRAM IS WRITTEN BESIDE WHERE IT WILL LIVE, AND RENAMED INTO PLACE,
// as the installer does it and for the same reasons. A rename swaps the whole
// file at once, so a program that is there is a whole one, and macOS stops
// trusting a program whose file was written into in place.
function place(fs, bytes, directory, program) {
  // Another first run may have finished while this one was downloading, and
  // the program it left may have been updated since. What is there stays.
  if (fs.existsSync(program))
    return program

  // Named so that no two runs can share it, in two containers either.
  const staging = `${program}.${randomUUID()}.download`

  try {
    fs.mkdirSync(directory, { recursive: true })
    fs.writeFileSync(staging, bytes)
    fs.chmodSync(staging, 0o755)
    fs.renameSync(staging, program)
  }
  catch (error) {
    fs.rmSync(staging, { force: true })

    // Two first runs at once both get this far, and Windows will not rename
    // over a program the other one has already started. What is there was
    // put there the same way, so it is used.
    if (fs.existsSync(program))
      return program

    throw new Error(`Could not save the program in ${directory}: ${error.message}`)
  }

  return program
}

module.exports = { assetName, ensureProgram, packedByRelease, parseChecksums }
