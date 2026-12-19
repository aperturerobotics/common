// Checks a model written in TypeScript, Foo.tla.ts, with tla-ts.
//
// tla-ts compiles a .tla.ts file into a TLA+ spec and its config: top-level
// let bindings are the state, exported functions the actions and exported
// predicates the invariants. The program the model imports, such as a real
// reducer, runs inside the spec through tla-ts's model of JavaScript, so a
// change to that code changes what the check sees. The compiled spec leans on
// values tla-ts computes ahead of the search and keeps outside its text, so
// only tla-ts's own check can run it; everystate checks every .tla model.
//
// tla-ts links the model's imports with Node's resolver, so an import must
// resolve under Node, and it refuses to compile under Bun.
//
// A model tagged @refines fails when this tla compiles no property for the tag,
// since tla 0.0.22 ignores the tag and would pass the model unchecked.

import fs from 'node:fs'
import path from 'node:path'
import type { TraceStep } from 'tla'
import { collisionOf, type ModelResult, type Simulate } from './check.js'
import type { Model } from './models.js'

// tsSuffix ends the file name of a model written in TypeScript.
export const tsSuffix = '.tla.ts'

// isTsModel reports whether model is written in TypeScript. Such a model is
// its own config: its spec and config are the same .tla.ts file.
export const isTsModel = (model: Model) => model.spec.endsWith(tsSuffix)

// checkTsModel compiles model and checks every state its actions reach. A
// simulate run checks it in full too, since a model small enough to write as
// TypeScript checks in seconds; the result says so by carrying no simulated
// field. A model that fails to compile or to run is reported as failed with
// its error rather than thrown.
export async function checkTsModel(
  model: Model,
  workers = 1,
  _simulate?: Simulate,
): Promise<ModelResult> {
  const start = performance.now()
  const failed = (status: string, rule: string, error: string) => ({
    ...model,
    ok: false,
    ms: performance.now() - start,
    status,
    states: 0,
    generated: 0,
    depth: 0,
    collision: { calculated: 0 },
    rule,
    error,
  })
  // The tla-ts package loads only for a run that checks a TypeScript model.
  const { check, compile, formatValue } = await import('tla')
  const file = path.resolve(model.spec)
  let r: Awaited<ReturnType<typeof check>>
  try {
    const source = fs.readFileSync(file, 'utf8')
    const spec = await compile({ source, fileName: file })
    const ignored = refinements(source).filter(
      (name) =>
        !new RegExp(`^PROPERTY\\b.*\\b${name}\\b`, 'm').test(spec.config),
    )
    if (ignored.length > 0)
      return failed(
        'error',
        'refines',
        `this tla compiles no check for @refines on ${ignored.join(', ')}`,
      )
    r = await check({
      source: spec.source,
      config: spec.config,
      loadModule: spec.loadModule,
      preparedModules: spec.preparedModules,
      learnKeys: spec.learnKeys,
      answerHost: spec.answerHost,
      workers,
      onPrint: () => {},
    })
  } catch (err) {
    return failed(
      'error',
      'error',
      err instanceof Error ? err.message : String(err),
    )
  }
  const states = r.distinctStates
  const generated = r.generatedStates
  const result = {
    ...model,
    ms: performance.now() - start,
    status: r.status === 'success' ? 'ok' : r.status,
    states,
    generated,
    depth: r.depth,
    collision: collisionOf(states, generated, r.fingerprintDistance),
  }
  if (r.status === 'success') return { ...result, ok: true }
  if (r.failure) {
    const error = r.failure.message ?? JSON.stringify(r.failure)
    return { ...result, ok: false, rule: 'error', error }
  }
  const v = r.violation
  return {
    ...result,
    ok: false,
    rule: v?.name ?? r.status,
    trace: v ? describeTsTrace(v.trace, v.loopStart, formatValue) : [],
    error: v?.message,
  }
}

// refinements returns the exported functions that source tags @refines. A tla
// release that predates the tag compiles no property for it and would pass the
// model without checking the refinement, so checkTsModel fails such a model
// instead.
function refinements(source: string): string[] {
  const tagged =
    /\/\*\*(?:(?!\*\/)[\s\S])*@refines\b(?:(?!\*\/)[\s\S])*\*\/\s*export\s+(?:const|function)\s+(\w+)/g
  return [...source.matchAll(tagged)].map((m) => m[1])
}

// describeTsTrace renders each state of a trace as describeTrace does for an
// everystate trace: the action that reached it, then the variables that
// changed from the state before.
function describeTsTrace(
  trace: TraceStep[],
  loopStart: number | undefined,
  format: (value: TraceStep['state'][string]) => string,
): string[] {
  let prev: Record<string, string> = {}
  return trace.map((step, i) => {
    const cur = Object.fromEntries(
      Object.entries(step.state).map(([k, v]) => [k, format(v)]),
    )
    const changed = Object.keys(cur).filter((k) => cur[k] !== prev[k])
    prev = cur
    const label = i === 0 ? 'Init' : (step.action ?? 'Next')
    const loop = i === loopStart ? '  <- loop starts here' : ''
    return `${i + 1}. ${label}: ${changed.map((k) => `${k} = ${cur[k]}`).join(', ')}${loop}`
  })
}
