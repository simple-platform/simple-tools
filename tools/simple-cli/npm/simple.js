#!/usr/bin/env node

// `simple`, for a copy installed from npm. It finds the program for this
// machine, downloads it on the first run if installing did not, and hands it
// the command line. program.js says where the program comes from.

const { spawn } = require('node:child_process')
const os = require('node:os')
const process = require('node:process')
const { ensureProgram } = require('./program')

ensureProgram().then(start, error => fail(error.message))

// THE LAUNCHER IS NOT TOLD TO EXIT AFTER A FAILURE. It sets the code it will
// end with and ends by itself. On Windows, a Node that is told to exit just
// after a download stops with "Assertion failed" and a code of its own, after
// the message and in place of the 1.
function fail(message) {
  console.error(message)
  process.exitCode = 1
}

// THE LAUNCHER STEPS ASIDE WHERE IT CAN. Node 22.15 and newer can replace
// itself with another program, everywhere but on Windows. From then on there
// is only the program: every signal reaches it once, its exit is its own, and
// nothing is left running when whoever started `simple` stops it.
//
// Where Node cannot, the launcher starts the program and waits for it.
function start(program) {
  const args = process.argv.slice(2)

  if (process.platform !== 'win32' && typeof process.execve === 'function') {
    try {
      process.execve(program, [program, ...args], process.env)
    }
    catch {
      // The program could not be started this way. The other way says why.
    }
  }

  wait(program, args)
}

function wait(program, args) {
  const child = spawn(program, args, { stdio: 'inherit' })

  // THE PROGRAM DECIDES WHAT A SIGNAL DOES, NOT THE LAUNCHER. Ctrl-C reaches
  // the program by itself, because a terminal sends it to everything it is
  // running, so the launcher only has to stay until the program has ended.
  // Passing it on would deliver it twice, and the program takes a second
  // Ctrl-C to mean "stop at once". The signals a terminal does not send are
  // passed on.
  //
  // A launcher that waits cannot tell a signal sent to it alone from one
  // sent to everything at once, so this is right for the usual senders and
  // not for every one: Ctrl-C sent to the launcher alone stops here, and a
  // signal sent to the whole group reaches the program twice. Stepping aside,
  // above, has neither fault.
  process.on('SIGINT', () => {})
  for (const signal of ['SIGTERM', 'SIGHUP'])
    process.on(signal, () => child.kill(signal))

  child.on('error', error => fail(`Could not start ${program}: ${error.message}`))

  // The launcher ends the way the program did, and by itself, as `fail` says
  // why: this can come right after a first run's download. A program that a
  // signal ended is reported the way a shell reports it: 128 plus the
  // signal's number.
  child.on('exit', (code, signal) => {
    process.exitCode = signal ? 128 + os.constants.signals[signal] : code
  })
}
