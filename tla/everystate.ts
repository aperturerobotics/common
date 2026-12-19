// Runs the everystate model checker on one spec and config.
//
// everystate is a native binary that the everystate package ships for each
// platform. One run checks one config and prints one JSON object as the last
// line of its stdout: the outcome, the state counts and, for a broken rule,
// the shortest trace with each value formatted as TLC prints it. A
// _POSSIBLE predicate prints a record of its witness counts on the line
// before.

import { spawn } from 'node:child_process'
import fs from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'

// EsStep is one state of an everystate trace: the action that reached it, null
// for an initial state, and each variable's value as TLC prints it.
export interface EsStep {
  action: string | null
  state: Record<string, string>
}

// EsResult is the JSON object everystate prints with -json. status is ok, or
// names what broke (invariant, invariant-init, property, deadlock and so on),
// or is error or setup-error with a message. name is the broken rule, or its
// source range when the rule has no name, such as a refinement's
// [][Next]_vars. loopTo is the index in trace where the cycle of a liveness
// counterexample begins.
export interface EsResult {
  status: string
  name?: string
  kind?: string
  message?: string
  generated?: number
  distinct?: number
  depth?: number
  loopTo?: number
  trace?: EsStep[]
  // mode is simulate for a -simulate run, which also reports the behaviours
  // it walked and the seed that repeats them; distinct and queue are -1.
  mode?: string
  traces?: number
  seed?: number
}

// EsRun is one finished run: its exit code, the parsed result when it printed
// one, and the tail of its other output for a run that did not.
export interface EsRun {
  code: number
  result?: EsResult
  output: string
}

// EsOptions configures one run.
export interface EsOptions {
  // spec is the .tla file to check and config the .cfg to check it under.
  spec: string
  config: string
  // library lists the directories searched for modules after the spec's own.
  library: string[]
  workers: number
  // limitMiB, when set, stops the run with exit code 255 once it needs more
  // memory than this.
  limitMiB?: number
  // onTick is called every 60 s while the run lasts, with the elapsed ms.
  onTick?: (ms: number) => void
  // simulate, when set, walks this many random behaviours of at most 100
  // steps instead of searching every state, from seed when it is set and a
  // random seed otherwise.
  simulate?: { num: number; seed?: number }
}

// everystateBinary returns the binary to run: EVERYSTATE_BINARY when set,
// otherwise the one the everystate package ships for this platform.
export function everystateBinary(): string {
  const override = process.env.EVERYSTATE_BINARY
  if (override) return override
  const main = createRequire(import.meta.url).resolve('everystate')
  const exe = process.platform === 'win32' ? 'everystate.exe' : 'everystate'
  const platform = `${process.platform}-${process.arch}`
  const file = path.join(path.dirname(main), '..', 'native', platform, exe)
  if (!fs.existsSync(file))
    throw new Error(
      `everystate ships no binary for ${platform}; set EVERYSTATE_BINARY`,
    )
  try {
    fs.accessSync(file, fs.constants.X_OK)
  } catch {
    // A package manager that drops the mode bit leaves it unexecutable.
    fs.chmodSync(file, 0o755)
  }
  return file
}

// signals are passed on to a running check, so that a stopped job stops the
// checker too rather than leaving it running without a parent.
const signals = ['SIGINT', 'SIGTERM', 'SIGHUP'] as const

// runEverystate runs one check and resolves when it exits. A signal sent to
// this process while the check runs stops the check and then this process, as
// the signal would have without the check.
export function runEverystate(options: EsOptions): Promise<EsRun> {
  const args = [
    '-json',
    '-workers',
    String(options.workers),
    `-DTLA-Library=${options.library.map((d) => path.resolve(d)).join(path.delimiter)}`,
    '-config',
    path.resolve(options.config),
  ]
  if (options.limitMiB !== undefined) args.push(`-Xmx${options.limitMiB}m`)
  if (options.simulate) {
    args.push('-simulate', `num=${options.simulate.num}`)
    if (options.simulate.seed !== undefined)
      args.push('-seed', String(options.simulate.seed))
  }
  args.push(path.basename(options.spec))
  return new Promise((resolve, reject) => {
    const child = spawn(everystateBinary(), args, {
      cwd: path.dirname(path.resolve(options.spec)),
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    const stdout: Buffer[] = []
    const stderr: Buffer[] = []
    child.stdout.on('data', (b: Buffer) => stdout.push(b))
    child.stderr.on('data', (b: Buffer) => stderr.push(b))
    const start = performance.now()
    const tick = options.onTick
      ? setInterval(() => options.onTick?.(performance.now() - start), 60_000)
      : undefined
    const forward = (signal: NodeJS.Signals) => {
      child.kill(signal)
      child.once('exit', () => {
        for (const s of signals) process.removeListener(s, forward)
        process.kill(process.pid, signal)
      })
    }
    for (const s of signals) process.on(s, forward)
    const done = () => {
      if (tick) clearInterval(tick)
      for (const s of signals) process.removeListener(s, forward)
    }
    child.on('error', (err) => {
      done()
      reject(err)
    })
    child.on('close', (code, signal) => {
      done()
      const out = Buffer.concat(stdout).toString('utf8')
      const err = Buffer.concat(stderr).toString('utf8')
      resolve({
        code: code ?? (signal ? 128 : 1),
        result: lastJson(out),
        output: tail(`${err}\n${out.replace(/^\{.*$/gm, '')}`),
      })
    })
  })
}

// lastJson parses the last line of out that holds a JSON object.
function lastJson(out: string): EsResult | undefined {
  const lines = out.split('\n')
  for (let i = lines.length - 1; i >= 0; i--) {
    if (!lines[i].startsWith('{')) continue
    try {
      return JSON.parse(lines[i]) as EsResult
    } catch {
      return undefined
    }
  }
  return undefined
}

// tail keeps the last few non-empty lines of a run's other output, enough to
// explain a crash without flooding a report.
function tail(text: string): string {
  return text
    .split('\n')
    .filter((l) => l.trim())
    .slice(-5)
    .join('\n')
}
