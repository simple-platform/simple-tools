// Run by npm when the package is installed. It downloads the program now, so
// the first `simple` does not have to.
//
// IT NEVER FAILS THE INSTALL. The launcher downloads a program that is
// missing, so nothing is lost when this step does not: on a machine that is
// offline while it installs, or with a package manager that runs no install
// scripts until it is told to, as pnpm does. A machine the CLI is not
// released for is told so here, and again by `simple` when it is run. An
// install that stopped there would stop every install of a project that
// merely lists the package, on a machine that never runs it.
//
// In a checkout of the repository there is nothing to download, and pnpm runs
// this for the workspace's own package on every install. So it says nothing
// there.

const { ensureProgram, packedByRelease } = require('./program')

if (packedByRelease())
  ensureProgram().catch(error => console.warn(error.message))
