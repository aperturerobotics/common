#!/usr/bin/env node
// Checks TLA+ specs with the everystate model checker, one run per config.
//
// A spec is checked once per model config beside it: Foo.tla pairs with
// Foo.cfg and with each Foo-<variant>.cfg in the same directory. A .cfg that
// pairs with no spec beside it fails the run, naming the file and how to name
// it, so that a run never reports a pass over fewer models than the directory
// holds. A .tla with no config is a helper module and is checked only through
// the specs that INSTANCE it. Module names resolve from the spec's own directory, then from
// the shared modules this package ships in tla/, such as Surface.tla.
//
// A spec with a view beside it, Foo.view.ts for Foo.tla, also has a state
// chart per config, Foo.chart.mmd for Foo.cfg, that aptre-tla chart writes and
// the check keeps current: a committed chart that differs from a fresh one
// fails the model.
//
// A spec with Foo.mutants.json beside it also checks each mutant listed there:
// the spec's source with exact text replacements, checked in memory. Each
// mutant removes a guard the code relies on, so each must break its expected
// rule; a mutant that still passes means the spec does not model what the
// guard protects, or the guard is dead code, and fails the run.
//
// A spec with a testdata directory beside it also checks each config mutant
// there: testdata/Foo-<name>.cfg checks Foo.tla under changed constants and
// names the rule it must break in a comment line, \* expect: <Rule>. A config
// mutant with no expect line fails the run unchecked.
//
// A mutant belongs to the config it runs against, so a run judges it only when
// the run checks that config: a mutant from Foo.mutants.json when its config
// is among the run's models, and a config mutant when a path names the spec,
// a directory holding it, or the testdata directory or config itself. Runs
// split by config, such as CI jobs, thus judge each mutant once between them.
//
// A config that sets CHECK_DEADLOCK FALSE and checks no PROPERTY fails
// unchecked unless a line \* deadlock: <reason> says why a state with no next
// step is fine, since such a config passes a model that can get stuck.
//
// A model written in TypeScript, Foo.tla.ts, is checked by tla-ts, which
// compiles it to TLA+ and runs the code it imports inside the spec (see
// typescript.ts). It needs no config and has no mutants or chart.
//
// Every result carries its state counts, so a baseline and a simpler design
// can be compared over the same bounds; -json prints one object per result.

import { createHash } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { type EsRun, type EsStep, runEverystate } from './everystate.js'
import {
  configMutantsOf,
  findConfigMutants,
  findModels,
  type Model,
  moduleLoader,
  sharedModulesDir,
  type Unmatched,
} from './models.js'
import { checkTsModel, isTsModel } from './typescript.js'

export {
  configMutantsOf,
  findConfigMutants,
  findModels,
  type Model,
  moduleLoader,
  sharedModulesDir,
  type Unmatched,
}

// ModelResult is the outcome of checking one Model.
export interface ModelResult extends Model {
  // pass when every invariant and property held, fail when one broke or the
  // model could not be checked.
  ok: boolean
  ms: number
  // status is everystate's status (ok, invariant, property, deadlock and
  // so on), unwitnessed for a _POSSIBLE goal no state reached, or error when
  // the model could not be checked; a rule false on constants alone counts as
  // invariant-violation.
  status: string
  // states, generated and depth count the distinct states, the generated
  // states and the longest shortest path of the search.
  states: number
  generated: number
  depth: number
  // collision estimates the chance that two distinct states shared a 64-bit
  // fingerprint, so that the search skipped one, as TLC estimates it.
  collision: Collision
  // rule names the broken invariant or property, or the status. A
  // broken temporal formula shows its text and module.
  rule?: string
  // trace is the shortest path to the broken rule, one line per state.
  trace?: string[]
  // error is the message of a model that could not be checked.
  error?: string
  // simulated is set for a -simulate run: the behaviours it walked and the
  // seed that repeats them. A simulated model that broke no rule is sim, not
  // pass, since it saw only those behaviours; states is 0, as a simulation
  // keeps no set of states.
  simulated?: { traces: number; seed: number }
}

// Simulate asks for num random behaviours instead of a search of every state,
// from seed when it is set.
export interface Simulate {
  num: number
  seed?: number
}

// Progress is how long a search has run, reported every 60 s while it runs:
// the checker reports no counts until it finishes.
export interface Progress {
  ms: number
}

// Collision holds TLC's two estimates of a fingerprint collision: calculated
// from the state counts, and observed from the closest pair of stored
// fingerprints. The checker measures the observed one only on a pass whose
// calculated estimate is at least 1e-10.
export interface Collision {
  calculated: number
  observed?: number
}

// collisionOf returns the estimates for a search that found states distinct
// states among generated, with the closest stored fingerprints distance apart.
export function collisionOf(
  states: number,
  generated: number,
  distance?: bigint,
): Collision {
  const calculated = states * ((generated - states) / 2 ** 64)
  if (distance === undefined || distance === 0n) return { calculated }
  return { calculated, observed: 1 / Number(distance) }
}

// viewOf returns the view beside spec, Foo.view.ts for Foo.tla, or undefined
// when the spec has none and so draws no chart.
export function viewOf(spec: string): string | undefined {
  const view = spec.slice(0, -'.tla'.length) + '.view.ts'
  return fs.existsSync(view) ? view : undefined
}

// chartOf names the chart a model draws: Foo.chart.mmd for Foo.cfg.
export const chartOf = (model: Model) =>
  model.config.slice(0, -'.cfg'.length) + '.chart.mmd'

// drawChart compiles model's state chart with the view module at view. The
// chart compiler loads only for a spec with a view.
export async function drawChart(model: Model, view: string): Promise<string> {
  const [{ chartModel }, exports] = await Promise.all([
    import('./chart/run.js'),
    // Modules cache by URL; the content hash loads an edited view afresh.
    import(
      `${pathToFileURL(path.resolve(view)).href}?${createHash('sha256').update(fs.readFileSync(view)).digest('hex')}`
    ) as Promise<object>,
  ])
  const { chart, report } = await chartModel(model, { ...exports })
  if (chart === undefined) throw new Error(`no chart to draw:\n${report}`)
  return chart
}

// staleChart compares model's committed chart with a fresh one and describes
// the difference, or returns undefined when the chart is current or the spec
// has no view.
async function staleChart(model: Model): Promise<string | undefined> {
  const view = viewOf(model.spec)
  if (view === undefined) return undefined
  const file = chartOf(model)
  const rewrite = `run: aptre-tla chart ${model.config}`
  let fresh: string
  try {
    fresh = await drawChart(model, view)
  } catch (err) {
    return `${view} could not draw the chart: ${err instanceof Error ? err.message : String(err)}`
  }
  if (!fs.existsSync(file)) return `${file} is missing; ${rewrite}`
  if (fs.readFileSync(file, 'utf8') !== fresh)
    return `${file} is stale; ${rewrite}`
  return undefined
}

// constantRule matches the setup error for a rule that depends on no variable
// and is false, which TLC reports as a violation.
const constantRule = /^The invariant of (\w+) is equal to FALSE$/

// location matches the name the checker gives a broken temporal formula, such as a
// refinement's [][Next]_vars: only its source range.
const location =
  /^line (\d+), col (\d+) to line (\d+), col (\d+) of module (\w+)$/

// ruleName names a broken rule. A rule the checker names by its source range shows
// the formula's text and its module instead.
function ruleName(
  name: string,
  source: string,
  loadModule: (name: string) => string | undefined,
): string {
  const m = location.exec(name)
  if (!m) return name
  const [l1, c1, l2, c2] = m.slice(1, 5).map(Number)
  const module = m[5]
  const text =
    /MODULE\s+(\w+)/.exec(source)?.[1] === module ? source : loadModule(module)
  const lines = text?.split('\n').slice(l1 - 1, l2) ?? []
  if (!lines.length) return name
  lines[lines.length - 1] = lines[lines.length - 1].slice(0, c2)
  lines[0] = lines[0].slice(c1 - 1)
  return `${lines.join(' ').replace(/\s+/g, ' ')} (${module} line ${l1})`
}

// possibleRule matches the failure of a _POSSIBLE goal that no state reached,
// naming the goal.
const possibleRule = /^The _POSSIBLE predicate (\w+) /

// missingSymbol matches the error for an operator no module in scope defines.
const missingSymbol = /^Unknown operator: `([^']+)'/

// standardModule names the standard module that defines each operator a spec
// most often uses without extending it.
const standardModule: Record<string, string> = {
  '+': 'Naturals',
  '-': 'Naturals',
  '*': 'Naturals',
  '<': 'Naturals',
  '>': 'Naturals',
  '<=': 'Naturals',
  '>=': 'Naturals',
  '\\leq': 'Naturals',
  '\\geq': 'Naturals',
  '..': 'Naturals',
  '%': 'Naturals',
  '\\div': 'Naturals',
  Nat: 'Naturals',
  Int: 'Integers',
  Cardinality: 'FiniteSets',
  IsFiniteSet: 'FiniteSets',
  Seq: 'Sequences',
  Len: 'Sequences',
  Append: 'Sequences',
  Head: 'Sequences',
  Tail: 'Sequences',
  SubSeq: 'Sequences',
}

// explain adds the fix to an error whose cause is a missing EXTENDS.
function explain(error: string): string {
  const module = standardModule[missingSymbol.exec(error)?.[1] ?? '']
  return module ? `${error} (add EXTENDS ${module})` : error
}

// describeTrace renders each state of a trace: the action that reached it,
// then the variables that changed from the state before. A liveness
// counterexample ends in a cycle: loopTo marks the state it returns to, or is
// -1 when the behaviour stutters in its last state, as TLC prints it.
function describeTrace(trace: EsStep[], loopTo?: number): string[] {
  let prev: Record<string, string> = {}
  const lines = trace.map((step, i) => {
    const cur = step.state
    const changed = Object.keys(cur).filter((k) => cur[k] !== prev[k])
    prev = cur
    const label = i === 0 ? 'Init' : (step.action ?? 'Next')
    const loop = i === loopTo ? '  <- loop starts here' : ''
    return `${i + 1}. ${label}: ${changed.map((k) => `${k} = ${cur[k]}`).join(', ')}${loop}`
  })
  if (loopTo === -1) lines.push(`${trace.length + 1}. Stuttering`)
  return lines
}

// checkModel checks one Model and, when its spec has a view, that its committed
// chart is current. A model the checker cannot check, such as one whose config names
// a rule that depends on no variable, is reported as failed with its error
// rather than thrown. onProgress is called every 60 s while the search runs.
// Given simulate, it walks random behaviours instead and leaves the chart
// unchecked.
export async function checkModel(
  model: Model,
  shared = sharedModulesDir(),
  workers = 1,
  onProgress?: (progress: Progress) => void,
  simulate?: Simulate,
): Promise<ModelResult> {
  if (isTsModel(model)) return checkTsModel(model, workers, simulate)
  const unexplained = unexplainedDeadlockOff(
    fs.readFileSync(model.config, 'utf8'),
  )
  if (unexplained) return unchecked(model, 'deadlock', unexplained)
  const r = await checkSource(
    model,
    undefined,
    shared,
    workers,
    onProgress,
    simulate,
  )
  if (simulate) return r
  const stale = await staleChart(model)
  if (stale === undefined) return r
  return {
    ...r,
    ok: false,
    rule: r.rule ?? 'chart',
    error: r.error ? `${r.error}\n${stale}` : stale,
  }
}

// deadlockOff matches a config line that turns deadlock checking off, and
// deadlockReason the comment that explains it, \* deadlock: <reason>.
const deadlockOff = /^\s*CHECK_DEADLOCK\s+FALSE\b/m
const deadlockReason = /^\\\* deadlock: \S/m
// propertyLine matches a config line that checks a temporal property.
const propertyLine = /^\s*PROPERT(Y|IES)\b/m

// unexplainedDeadlockOff returns why a config may not be checked as written:
// it turns deadlock checking off and checks no property, so a state where
// nothing can happen passes unseen, and no \* deadlock: <reason> line says
// why stopping is fine. It returns undefined for any other config. A config
// with a PROPERTY is left to it: a liveness property catches a stop it rules
// out. Config mutants are exempt, as they must break their expected rule.
export function unexplainedDeadlockOff(config: string): string | undefined {
  if (!deadlockOff.test(config) || propertyLine.test(config)) return undefined
  if (deadlockReason.test(config)) return undefined
  return 'CHECK_DEADLOCK FALSE with no PROPERTY needs a \\* deadlock: <reason> line saying why a state with no next step is fine, or a Done step that ends the run deliberately'
}

// unchecked returns the failed result of a model refused before its search,
// breaking rule for the reason error gives.
function unchecked(model: Model, rule: string, error: string): ModelResult {
  return {
    ...model,
    ok: false,
    ms: 0,
    status: 'error',
    states: 0,
    generated: 0,
    depth: 0,
    collision: { calculated: 0 },
    rule,
    error,
  }
}

// checkSource checks one Model's rules over its spec or, given source, over a
// mutant of it. A mutant's text is written beside nothing else, into a new
// directory, and the spec's own directory is searched for modules after it.
async function checkSource(
  model: Model,
  source: string | undefined,
  shared: string,
  workers: number,
  onProgress?: (progress: Progress) => void,
  simulate?: Simulate,
): Promise<ModelResult> {
  const loadModule = moduleLoader(model.spec, shared)
  const start = performance.now()
  const empty = {
    states: 0,
    generated: 0,
    depth: 0,
    collision: { calculated: 0 },
  }
  const failed = (status: string, rule: string, error: string) => ({
    ...model,
    ...empty,
    ok: false,
    ms: performance.now() - start,
    status,
    rule,
    error,
  })
  const dir =
    source === undefined
      ? undefined
      : fs.mkdtempSync(path.join(os.tmpdir(), 'aptre-tla-'))
  let run: EsRun
  try {
    let spec = model.spec
    if (dir !== undefined && source !== undefined) {
      spec = path.join(dir, path.basename(model.spec))
      fs.writeFileSync(spec, source)
    }
    const limit = Number(process.env.TLA_LIMIT_MIB)
    run = await runEverystate({
      spec,
      config: model.config,
      library:
        dir === undefined ? [shared] : [path.dirname(model.spec), shared],
      workers,
      limitMiB: limit > 0 ? Math.floor(limit) : undefined,
      onTick: onProgress && ((ms) => onProgress({ ms })),
      simulate,
    })
  } catch (err) {
    return failed(
      'error',
      'error',
      err instanceof Error ? err.message : String(err),
    )
  } finally {
    if (dir !== undefined) fs.rmSync(dir, { recursive: true, force: true })
  }
  const j = run.result
  const message = j?.message ?? run.output
  const unwitnessed = possibleRule.exec(message)?.[1]
  const constant = constantRule.exec(message)?.[1]
  if (constant) return failed('invariant-violation', constant, message)
  if (
    !j ||
    (!unwitnessed && (j.status === 'error' || j.status === 'setup-error'))
  )
    return failed(
      'error',
      'error',
      explain(message || `everystate exited with code ${run.code}`),
    )
  const states = Math.max(j.distinct ?? 0, 0)
  const generated = j.generated ?? 0
  const r = {
    ...model,
    ms: performance.now() - start,
    status: unwitnessed ? 'unwitnessed' : j.status,
    states,
    generated,
    depth: j.depth ?? 0,
    collision: collisionOf(states, generated),
    ...(j.mode === 'simulate'
      ? { simulated: { traces: j.traces ?? 0, seed: j.seed ?? 0 } }
      : {}),
  }
  if (run.code === 0 && j.status === 'ok') return { ...r, ok: true }
  const text = source ?? fs.readFileSync(model.spec, 'utf8')
  return {
    ...r,
    ok: false,
    rule:
      unwitnessed ?? (j.name ? ruleName(j.name, text, loadModule) : j.status),
    trace: describeTrace(j.trace ?? [], j.loopTo),
    error: j.message,
  }
}

// Mutant is one entry of Foo.mutants.json: the spec with a guard removed.
export interface Mutant {
  name: string
  // replace lists [from, to] pairs applied to the spec's source in order. Each
  // from must occur exactly once, so a mutant cannot go stale silently.
  replace: [string, string][]
  // expect, when set, names the rule the mutant must break: an invariant or
  // property name, deadlock, or the module of a broken formula, such as the
  // interface a refinement implements.
  expect?: string
  // config names the config to check, relative to the spec; the default is
  // Foo.cfg.
  config?: string
}

// MutantVerdict is kill when the mutant broke its expected rule, LIVE when it
// still passed, MISS when it broke another rule, ERROR when it checked nothing,
// such as on a parse or constant error or with no expected rule to judge, and
// stale when its text no longer matches the spec. Only kill passes the run.
export type MutantVerdict = 'kill' | 'LIVE' | 'MISS' | 'ERROR' | 'stale'

// MutantResult is the outcome of checking one Mutant.
export interface MutantResult extends ModelResult {
  mutant: Mutant
  verdict: MutantVerdict
}

// mutantsOf returns the mutants listed beside spec, Foo.mutants.json for
// Foo.tla, or none. A model written in TypeScript has none.
export function mutantsOf(spec: string): Mutant[] {
  if (!spec.endsWith('.tla')) return []
  const file = spec.slice(0, -'.tla'.length) + '.mutants.json'
  return fs.existsSync(file)
    ? (JSON.parse(fs.readFileSync(file, 'utf8')) as Mutant[])
    : []
}

// expectLine matches a config mutant's expect line, \* expect: <Rule>.
const expectLine = /^\\\* expect: (\S+)\s*$/m

// configMutant returns the Mutant a config mutant runs as: no replacements,
// its config, and the rule its expect line names, or no rule without one.
export function configMutant(model: Model): Mutant {
  return {
    name: path.basename(model.config, '.cfg'),
    replace: [],
    expect: expectLine.exec(fs.readFileSync(model.config, 'utf8'))?.[1],
    config: path.relative(path.dirname(model.spec), model.config),
  }
}

// moduleOf matches the module ruleName shows for a broken formula.
const moduleOf = /\((\w+) line \d+\)$/

// breaks reports whether rule, a broken rule's name, is expect: the same name,
// or for a formula, its module.
const breaks = (rule: string | undefined, expect: string) =>
  rule === expect || moduleOf.exec(rule ?? '')?.[1] === expect

// unjudged returns the result of a mutant that was not checked.
export function unjudged(
  model: Model,
  mutant: Mutant,
  verdict: 'ERROR' | 'stale',
  error: string,
): MutantResult {
  return {
    ...unchecked(model, verdict === 'stale' ? 'stale' : 'error', error),
    mutant,
    verdict,
  }
}

// applyMutant returns source with each of mutant's replacements applied, and
// throws when a from text does not occur exactly once.
function applyMutant(source: string, mutant: Mutant): string {
  let out = source
  for (const [from, to] of mutant.replace) {
    const n = out.split(from).length - 1
    if (n !== 1)
      throw new Error(`text occurs ${n} times, want 1: ${JSON.stringify(from)}`)
    out = out.replace(from, () => to)
  }
  return out
}

// checkMutant checks one mutant of spec. A run that errors or checks no state
// tested nothing, so it is an ERROR and never a kill. onProgress is called
// every 60 s while the search runs.
export async function checkMutant(
  spec: string,
  mutant: Mutant,
  shared = sharedModulesDir(),
  workers = 1,
  onProgress?: (progress: Progress) => void,
): Promise<MutantResult> {
  const model = { spec, config: configOf(spec, mutant) }
  let source: string
  try {
    source = applyMutant(fs.readFileSync(spec, 'utf8'), mutant)
  } catch (err) {
    const error = err instanceof Error ? err.message : String(err)
    return unjudged(model, mutant, 'stale', error)
  }
  const r = await checkSource(model, source, shared, workers, onProgress)
  const verdict: MutantVerdict =
    r.status === 'error' || r.states === 0
      ? 'ERROR'
      : r.ok
        ? 'LIVE'
        : !mutant.expect || breaks(r.rule, mutant.expect)
          ? 'kill'
          : 'MISS'
  return { ...r, mutant, verdict }
}

// configOf returns the path of the config mutant runs against: the one it
// names beside spec, or Foo.cfg.
function configOf(spec: string, mutant: Mutant): string {
  return path.join(
    path.dirname(spec),
    mutant.config ?? path.basename(spec).slice(0, -'.tla'.length) + '.cfg',
  )
}

// judgedMutants returns the mutants of spec, from Foo.mutants.json, that a run
// which checked the configs in checked, as absolute paths, judges: those
// whose config it checked, and those whose config is none of the spec's
// models, which no run checks and so must fail where the spec is checked.
export function judgedMutants(spec: string, checked: Set<string>): Mutant[] {
  const models = new Set(
    [...findModels(spec)].map((m) => path.resolve(m.config)),
  )
  return mutantsOf(spec).filter((mutant) => {
    const config = path.resolve(configOf(spec, mutant))
    return checked.has(config) || !models.has(config)
  })
}

const usage = `usage: aptre-tla [-json] [-workers N] [-simulate N [-seed N]] [path...]
       aptre-tla chart [path...]

Checks every TLA+ spec with a .cfg beside it under each path (default: the
working directory) and every model written in TypeScript as Foo.tla.ts, that
the chart of each spec with a Foo.view.ts is current,
and that each mutant in Foo.mutants.json, and each config mutant in testdata/
beside the spec, breaks its expected rule. A .cfg that pairs with no spec, as
Foo.cfg or Foo-<variant>.cfg beside Foo.tla, fails the run. A config mutant names its rule in a
line \\* expect: <Rule>; a path may name a testdata directory or one config in
it. A mutant prints kill when it broke that rule, MISS when it broke another,
LIVE when it passed and ERROR when it checked nothing. A mutant is judged only
in a run that checks its config: a Foo.mutants.json mutant when its config is
among the models checked, a config mutant when a path names its spec, a
directory holding it, or the mutant itself. A config that sets CHECK_DEADLOCK
FALSE and checks no PROPERTY fails unless a line \\* deadlock: <reason> says
why stopping is fine. Prints the
state counts of every result, its calculated and observed chance of a
fingerprint collision, and the shortest trace to each broken rule;
TLA_MUTANT_TRACES=1 also prints each killing trace. chart writes the charts.

-simulate N walks N random behaviours of at most 100 steps for each config
instead of every state, a quick smoke check before a long exhaustive run. It
prints sim, never pass, for a config that broke no rule, with the seed that
repeats the run; -seed N picks the seed. It judges no mutant and no chart,
and checks a Foo.tla.ts model in full.

A search that runs past a minute prints a progress line to stderr every 60 s
naming it and its running time. SIGINT and SIGTERM stop the checker too.
TLA_LIMIT_MIB fails a check that needs more than that many MiB.
EVERYSTATE_BINARY names the checker binary to run instead of the one the
everystate package ships.
Exits 1 when a model fails or a mutant is not a kill, and 2 when the arguments are
wrong, such as a missing path or a spec file with no config beside it. A
directory with no models passes.`

// usageError prints message and the usage, and returns the exit code for a
// usage error.
function usageError(message: string): number {
  console.error(`aptre-tla: ${message}\n\n${usage}`)
  return 2
}

// formatCollision shows the calculated estimate, then the observed one when
// the checker measured it.
function formatCollision(c: Collision): string {
  const e = (p: number) => p.toExponential(1)
  return c.observed === undefined
    ? e(c.calculated)
    : `${e(c.calculated)}/${e(c.observed)}`
}

// printResult prints one result as a line, followed by its error and trace
// when it failed, or as one JSON object.
function printResult(
  json: boolean,
  r: ModelResult | MutantResult,
  name: string,
): void {
  const mutant = 'verdict' in r
  if (json) {
    console.log(
      JSON.stringify({ kind: mutant ? 'mutant' : 'model', name, ...r }),
    )
    return
  }
  const verdict = mutant
    ? r.verdict
    : !r.ok
      ? 'FAIL'
      : r.simulated
        ? 'sim'
        : 'pass'
  const sim = !mutant && r.simulated
  const stats = sim
    ? `${String(sim.traces).padStart(7)} traces ${String(r.depth).padStart(3)} deep ${r.ms.toFixed(0).padStart(6)} ms  seed ${sim.seed}`
    : `${String(r.states).padStart(7)} states ${String(r.depth).padStart(3)} deep ${r.ms.toFixed(0).padStart(6)} ms  collision ${formatCollision(r.collision)}`
  const want =
    mutant && r.verdict !== 'kill' && r.mutant.expect
      ? `  want ${r.mutant.expect}`
      : ''
  console.log(
    `${verdict.padEnd(5)} ${stats}  ${name}${r.rule ? `  ${r.rule}` : ''}${want}`,
  )
  const passed = mutant ? r.verdict === 'kill' : r.ok
  if (passed && !(mutant && process.env.TLA_MUTANT_TRACES)) return
  for (const line of r.error?.split('\n') ?? []) console.log(`      ${line}`)
  for (const line of r.trace ?? []) console.log(`      ${line}`)
}

// main checks every Model and mutant under the given paths, the working
// directory when none are given, and prints one line per result.
async function main(args: string[]): Promise<number> {
  if (args[0] === 'chart') return writeCharts(args.slice(1))
  let json = false
  let workers = 1
  let simulate: Simulate | undefined
  let seed: number | undefined
  const targets: string[] = []
  for (let i = 0; i < args.length; i++) {
    const a = args[i]
    if (a === '-h' || a === '-help' || a === '--help') {
      console.log(usage)
      return 0
    }
    if (a === '-json') json = true
    else if (a === '-workers') workers = Number(args[++i])
    else if (a === '-simulate') simulate = { num: Number(args[++i]) }
    else if (a === '-seed') seed = Number(args[++i])
    else if (a.startsWith('-')) return usageError(`unknown flag ${a}`)
    else if (!fs.existsSync(a)) return usageError(`no such path: ${a}`)
    else targets.push(a)
  }
  if (!Number.isInteger(workers) || workers < 1)
    return usageError('-workers takes a positive integer')
  if (simulate && !(Number.isInteger(simulate.num) && simulate.num > 0))
    return usageError('-simulate takes a positive integer')
  if (seed !== undefined) {
    if (!simulate) return usageError('-seed needs -simulate')
    if (!Number.isSafeInteger(seed) || seed < 0)
      return usageError('-seed takes a non-negative integer')
    simulate.seed = seed
  }
  const limit = Number(process.env.TLA_LIMIT_MIB ?? Infinity)
  if (!(limit > 0)) return usageError('TLA_LIMIT_MIB takes a positive number')
  return checkAll(sharedModulesDir(), workers, json, targets, simulate)
}

// ticker prints a line to stderr every 60 s while the check of name runs, so
// a job log shows what a long or stopped run was doing.
const ticker = (name: string) => (p: Progress) =>
  console.error(`progress  ${name}  ${(p.ms / 1000).toFixed(0)}s`)

// checkAll checks every Model and mutant under targets and prints one line
// per result. Given simulate, it walks random behaviours of each Model and
// judges no mutant.
async function checkAll(
  shared: string,
  workers: number,
  json: boolean,
  targets: string[],
  simulate?: Simulate,
): Promise<number> {
  let failed = 0
  let count = 0
  const specs = new Set<string>()
  // checked holds each model config checked, as an absolute path; whole holds
  // each spec a path named whole, by its file or a directory holding it,
  // whose config mutants the run judges.
  const checked = new Set<string>()
  const whole = new Set<string>()
  // configMutants holds the config mutants to judge, by config path: those of
  // each spec checked, and those a target names, a testdata directory or a
  // config in one.
  const configMutants = new Map<string, Model>()
  const addConfigMutants = (models: Model[]) =>
    models.forEach((m) => configMutants.set(m.config, m))
  // unmatched fails a config that pairs with no spec: checking nothing for it
  // would pass a run over fewer models than the directory holds.
  let found = 0
  const unmatched: Unmatched = (config, fix) => {
    found++
    failed++
    const name = path.relative('.', config)
    const error = `matches no spec: ${fix}`
    if (json) console.log(JSON.stringify({ kind: 'unmatched', name, error }))
    else console.log(`${'FAIL'.padEnd(5)} ${name}  ${error}`)
  }
  for (const target of targets.length ? targets : ['.']) {
    const resolved = path.resolve(target)
    const testdata = fs.statSync(resolved).isFile()
      ? findConfigMutants(path.dirname(resolved)).filter(
          (m) => m.config === resolved,
        )
      : findConfigMutants(resolved)
    addConfigMutants(testdata)
    found = testdata.length
    const byConfig = target.endsWith('.cfg')
    for (const model of findModels(target, unmatched)) {
      found++
      count++
      specs.add(model.spec)
      checked.add(path.resolve(model.config))
      if (!byConfig) whole.add(model.spec)
      const name = path.relative('.', model.config)
      const r = await checkModel(model, shared, workers, ticker(name), simulate)
      printResult(json, r, name)
      if (!r.ok) failed++
    }
    if (found === 0 && fs.statSync(target).isFile())
      return usageError(`${target} has no Foo.cfg beside its Foo.tla`)
  }
  let mutants = 0
  if (simulate) {
    if (!json) console.log(`${count} model(s) simulated, ${failed} failed`)
    return failed ? 1 : 0
  }
  for (const spec of specs) {
    if (whole.has(spec)) addConfigMutants(configMutantsOf(path.resolve(spec)))
    for (const mutant of judgedMutants(spec, checked)) {
      mutants++
      const name = `${path.relative('.', spec)} mutant "${mutant.name}"`
      const r = await checkMutant(spec, mutant, shared, workers, ticker(name))
      printResult(json, r, name)
      if (r.verdict !== 'kill') failed++
    }
  }
  for (const model of configMutants.values()) {
    mutants++
    const mutant = configMutant(model)
    const name = path.relative('.', model.config)
    const r =
      mutant.expect === undefined
        ? unjudged(model, mutant, 'ERROR', 'no \\* expect: <Rule> line')
        : await checkMutant(model.spec, mutant, shared, workers, ticker(name))
    printResult(json, r, name)
    if (r.verdict !== 'kill') failed++
  }
  if (!json)
    console.log(`${count} model(s), ${mutants} mutant(s), ${failed} failed`)
  return failed ? 1 : 0
}

// writeCharts writes the chart of every Model under the given paths whose spec
// has a view, and exits 1 when one could not be drawn.
async function writeCharts(args: string[]): Promise<number> {
  let failed = 0
  for (const target of args.length ? args : ['.']) {
    for (const model of findModels(target)) {
      const view = viewOf(model.spec)
      if (view === undefined) continue
      const file = chartOf(model)
      try {
        const chart = await drawChart(model, view)
        const same =
          fs.existsSync(file) && fs.readFileSync(file, 'utf8') === chart
        if (!same) fs.writeFileSync(file, chart)
        console.log(
          `${same ? 'current' : 'wrote  '}  ${path.relative('.', file)}`,
        )
      } catch (err) {
        failed++
        console.log(`FAIL     ${path.relative('.', file)}`)
        console.log(
          `         ${err instanceof Error ? err.message : String(err)}`,
        )
      }
    }
  }
  return failed ? 1 : 0
}

if (
  process.argv[1] &&
  fs.realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  process.exitCode = await main(process.argv.slice(2))
}
