// Installs the packed npm package the way a user does, on the machine this is
// run on, and starts `simple` through it.
//
//   node check-package.js <package.tgz> <folder of the release's programs> <version>
//
// The release workflow runs it on each machine the CLI is released for, with
// the package it is about to publish and the programs it built. The package's
// release does not exist yet at that point, so the programs are handed out by
// a server started here, and the package is pointed at it.
//
// THE REFUSAL IS SEEN ON EVERY RUN. A check that has only ever passed has not
// been shown to check anything. So the package is first offered its program
// with one byte added, and has to refuse it, before it is offered the real
// one.

const { Buffer } = require('node:buffer')
const { spawn } = require('node:child_process')
const fs = require('node:fs')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const process = require('node:process')
const { assetName } = require('./program')

const WINDOWS = process.platform === 'win32'

// WHO THE PACKAGE SAYS IT COMES FROM. A directory that lists a company's
// official tools tells that an npm package is the company's own by two
// things in its package.json: a homepage on the company's domain, and the
// repository it is built from. A package that lost either would still
// install and run, and would stop being counted as ours without anyone
// noticing. So the packed file is asked for both before it is published.
//
// The repository is written the way the SDK's package writes its own, in the
// `simple-sdks` repository. npm also reads it to decide whether an upload
// from this repository may be trusted.
const HOMEPAGE = 'https://simple.dev'
const REPOSITORY = {
  directory: 'tools/simple-cli',
  type: 'git',
  url: 'https://github.com/simple-platform/simple-tools.git',
}

// Where npm puts a package installed with `--global --prefix <folder>`: the
// command, and the folder the package itself is in.
function commandIn(prefix) {
  return WINDOWS ? path.join(prefix, 'simple.cmd') : path.join(prefix, 'bin', 'simple')
}

function packageIn(prefix) {
  const modules = WINDOWS ? path.join(prefix, 'node_modules') : path.join(prefix, 'lib', 'node_modules')

  return path.join(modules, '@simpleplatform', 'cli')
}

function programIn(prefix) {
  return path.join(packageIn(prefix), 'bin', WINDOWS ? 'simple.exe' : 'simple')
}

// Hands out the programs in a folder: as they are under /real, and with one
// byte added under /changed.
function serve(folder) {
  const server = http.createServer((request, response) => {
    const [, kind, name] = request.url.split('/')
    const file = path.join(folder, path.basename(name ?? ''))

    if (!['changed', 'real'].includes(kind) || !fs.existsSync(file)) {
      response.writeHead(404).end()
      return
    }

    const bytes = fs.readFileSync(file)
    response.end(kind === 'changed' ? Buffer.concat([bytes, Buffer.from([0])]) : bytes)
  })

  return new Promise(resolve => server.listen(0, '127.0.0.1', () => resolve(server)))
}

// Runs a command to its end and answers with how it ended and what it wrote.
// npm and the installed `simple` are command files on Windows, which only a
// shell starts. So there the command is handed to a shell as one line, with
// each argument quoted in case it has a space in it.
//
// A COMMAND THE SHELL HAS TO FIND IS NOT QUOTED. Windows tells a command file
// that was found under a quoted name that it is in the current folder. npm's
// command file looks for npm beside itself, so `"npm"` ends with "Cannot find
// module" where `npm` works. A command given by its whole path is quoted like
// an argument: it is not looked for, so it is told the right folder.
function run(command, args, env = {}) {
  const options = { env: { ...process.env, ...env } }
  const quoted = word => `"${word}"`

  return new Promise((resolve, reject) => {
    const child = WINDOWS
      ? spawn([path.isAbsolute(command) ? quoted(command) : command, ...args.map(quoted)].join(' '), { ...options, shell: true })
      : spawn(command, args, options)
    const wrote = { stderr: '', stdout: '' }

    child.stdout.on('data', data => wrote.stdout += data)
    child.stderr.on('data', data => wrote.stderr += data)
    child.on('error', reject)
    child.on('close', status => resolve({ status, ...wrote }))
  })
}

// How a command ended and what it wrote, for a check that did not pass.
function ended(result) {
  return `it ended with ${result.status} and wrote:\n${result.stdout}${result.stderr}`
}

function check(holds, what, found) {
  if (holds) {
    process.stdout.write(`ok    ${what}\n`)
    return
  }

  process.stdout.write(`FAIL  ${what}\n`)
  if (found)
    process.stdout.write(`      ${found}\n`)

  throw new Error(`The npm package did not pass: ${what}`)
}

async function main() {
  const [packageFile, programs, version] = process.argv.slice(2)
  if (!packageFile || !programs || !version)
    throw new Error('usage: node check-package.js <package.tgz> <folder of the release\'s programs> <version>')

  const asset = assetName(process.platform, process.arch)
  if (!fs.existsSync(path.join(programs, asset)))
    throw new Error(`${programs} has no ${asset}, which is the program for this machine.`)

  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'simple-cli-npm-'))
  const server = await serve(programs)
  const address = `http://127.0.0.1:${server.address().port}`
  const changed = { SIMPLE_CLI_DOWNLOAD_URL: `${address}/changed` }
  const real = { SIMPLE_CLI_DOWNLOAD_URL: `${address}/real` }
  const nowhere = { SIMPLE_CLI_DOWNLOAD_URL: 'http://127.0.0.1:1' }

  // The package's install script is run whatever this machine's npm is set
  // to: a machine set to run none would pass over the step being checked.
  const install = (prefix, env) => run('npm', ['install', '--global', '--prefix', prefix, '--ignore-scripts=false', '--foreground-scripts', path.resolve(packageFile)], env)

  try {
    // A program that is not the one the package was published with.
    const first = path.join(scratch, 'first')
    let result = await install(first, changed)
    check(result.status === 0, 'installing succeeds when the download is refused', ended(result))
    check(!fs.existsSync(programIn(first)), 'installing keeps no program that does not match its checksum')

    // npm copies package.json out of the packed file as it is, so what the
    // installed one says is what the packed file says.
    const says = JSON.parse(fs.readFileSync(path.join(packageIn(first), 'package.json'), 'utf8'))
    check(says.homepage === HOMEPAGE, `the package names ${HOMEPAGE} as its homepage`, `it names: ${JSON.stringify(says.homepage)}`)
    check(
      Object.keys(REPOSITORY).every(key => says.repository?.[key] === REPOSITORY[key]),
      `the package names its repository as ${REPOSITORY.url}, folder ${REPOSITORY.directory}`,
      `it names: ${JSON.stringify(says.repository)}`,
    )

    result = await run(commandIn(first), ['--version'], changed)
    // The code is asked for exactly: a launcher that said the right thing and
    // then stopped some other way would pass a looser check.
    check(result.status === 1 && result.stderr.includes('does not match the checksum'), '`simple` refuses a program that does not match its checksum, and ends with 1', ended(result))
    check(!fs.existsSync(programIn(first)), '`simple` keeps no program that does not match its checksum')

    // The same install, once the real program is on offer: the first run
    // downloads what installing could not.
    result = await run(commandIn(first), ['--version'], real)
    check(result.status === 0 && result.stdout.trim() === `simple version ${version}`, `\`simple\` downloads the program on its first run and answers "simple version ${version}"`, ended(result))

    // A fresh install, with the real program on offer from the start.
    const second = path.join(scratch, 'second')
    result = await install(second, real)
    check(result.status === 0 && fs.existsSync(programIn(second)), 'installing downloads the program', ended(result))

    result = await run(commandIn(second), ['--version'], nowhere)
    check(result.status === 0 && result.stdout.trim() === `simple version ${version}`, '`simple` runs the program that is there, with nowhere to download from', ended(result))

    // The launcher ends the way the program does.
    const direct = await run(programIn(second), ['no-such-command'])
    result = await run(commandIn(second), ['no-such-command'], nowhere)
    check(direct.status !== 0 && result.status === direct.status, `\`simple\` ends with the program's own exit code (${direct.status} for a command that does not exist)`, ended(result))
  }
  finally {
    server.close()
    fs.rmSync(scratch, { force: true, maxRetries: 5, recursive: true })
  }
}

main().catch((error) => {
  console.error(error.message)
  process.exit(1)
})
