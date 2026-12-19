import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  chartOf,
  checkModel,
  checkMutant,
  configMutant,
  configMutantsOf,
  drawChart,
  findConfigMutants,
  findModels,
  judgedMutants,
  mutantsOf,
  unexplainedDeadlockOff,
} from './check.js'

const testdata = path.join(
  path.dirname(fileURLToPath(import.meta.url)),
  'testdata',
)

describe('aptre-tla', () => {
  it('passes the working designs and fails the broken ones with their rule', async () => {
    const results: Record<
      string,
      { ok: boolean; rule?: string; trace?: string[]; error?: string }
    > = {}
    for (const model of findModels(testdata)) {
      if (model.spec.endsWith('.tla.ts')) continue
      const r = await checkModel(model)
      expect(r.ms).toBeLessThan(1000)
      results[path.basename(model.config)] = r
    }
    expect(Object.keys(results).sort()).toEqual([
      'ChallengeCard-private.cfg',
      'ChallengeCard-shared-buttons.cfg',
      'ChallengeCard-shared.cfg',
      'Counter.cfg',
      'MapPicker-all.cfg',
      'MapPicker-rule.cfg',
      'Reach-stalled.cfg',
      'Reach.cfg',
      'Worker.cfg',
    ])
    // A passing model reports the size of its search.
    expect(results['Worker.cfg']).toMatchObject({
      ok: true,
      states: 580,
      depth: 16,
    })
    expect(results['ChallengeCard-private.cfg'].ok).toBe(true)
    // A _POSSIBLE goal passes when some state reaches it and fails when none
    // does; both charts draw every reachable state.
    expect(results['Reach.cfg'].ok).toBe(true)
    expect(results['Reach-stalled.cfg']).toMatchObject({
      ok: false,
      rule: 'Shipped',
    })
    expect(results['Reach-stalled.cfg'].error).not.toMatch(/could not draw/)
    expect(results['MapPicker-rule.cfg'].ok).toBe(true)
    // The shipped card: Mira, the challenger, presses Accept and is refused.
    expect(results['ChallengeCard-shared-buttons.cfg']).toMatchObject({
      ok: false,
      rule: 'EveryButtonWorks',
      trace: [
        '1. Init: refused = {}, challenge = "open"',
        '2. Press: refused = {<<"mira", "accept">>}',
      ],
    })
    expect(results['ChallengeCard-shared.cfg']).toMatchObject({
      ok: false,
      rule: 'ChallengerCanWithdraw',
    })
    // A rule on constants alone fails before the search; it still names the
    // rule, and Surface resolves from the shared modules.
    expect(results['MapPicker-all.cfg']).toMatchObject({
      ok: false,
      rule: 'EveryShownActionWorks',
    })
    // A spec that uses < without EXTENDS Naturals is told which module to add.
    expect(results['Counter.cfg'].error).toMatch(/\(add EXTENDS Naturals\)$/)
  })

  it('checks a TypeScript model through the code it imports', async () => {
    const dir = path.join(testdata, 'typescript')
    const models = [...findModels(dir)]
    expect(models.map((m) => path.basename(m.config))).toEqual([
      'door-refines-shut.tla.ts',
      'door-stays-shut.tla.ts',
      'door.tla.ts',
    ])
    expect(models.every((m) => m.spec === m.config)).toBe(true)
    expect(mutantsOf(models[2].spec)).toEqual([])
    const door = await checkModel(models[2])
    expect(door).toMatchObject({ ok: true, status: 'ok', states: 3 })
    // The door opens, so it does not refine Shut.tla: a tla that checks the
    // refinement fails it, and one that ignores @refines must not pass it.
    const refines = await checkModel(models[0])
    expect(refines.ok).toBe(false)
    const shut = await checkModel(models[1])
    expect(shut).toMatchObject({ ok: false, rule: 'staysShut' })
    expect(shut.trace?.map((l) => l.split(':')[0])).toEqual([
      '1. Init',
      '2. press',
      '3. press',
    ])
  }, 60_000)

  it('gives the same result on more workers', async () => {
    // CI checks with -workers N; the verdict and counts must not depend on it.
    const model = [...findModels(testdata)].find(
      (m) => path.basename(m.config) === 'Worker.cfg',
    )
    expect(model).toBeDefined()
    const one = await checkModel(model!, undefined, 1)
    const four = await checkModel(model!, undefined, 4)
    expect(four).toMatchObject({
      ok: one.ok,
      states: one.states,
      generated: one.generated,
      depth: one.depth,
    })
  })

  it('walks random behaviours under simulate and still fails a broken rule', async () => {
    const byName = (name: string) =>
      [...findModels(testdata)].find((m) => path.basename(m.config) === name)!
    const sim = { num: 50, seed: 7 }
    // A simulation that breaks nothing is not a pass of every state: it
    // reports its behaviours and seed, and no state count.
    const worker = await checkModel(
      byName('Worker.cfg'),
      undefined,
      1,
      undefined,
      sim,
    )
    expect(worker).toMatchObject({
      ok: true,
      states: 0,
      simulated: { traces: 50, seed: 7 },
    })
    const broken = await checkModel(
      byName('ChallengeCard-shared-buttons.cfg'),
      undefined,
      1,
      undefined,
      sim,
    )
    expect(broken).toMatchObject({ ok: false, rule: 'EveryButtonWorks' })
  })

  it('kills each listed mutant and fails one that survives or goes stale', async () => {
    const spec = path.join(testdata, 'worker', 'Worker.tla')
    const verdicts: Record<string, string> = {}
    for (const mutant of mutantsOf(spec)) {
      const r = await checkMutant(spec, mutant)
      verdicts[mutant.name] = `${r.verdict} ${r.rule}`
    }
    // A refinement failure shows the formula and the interface it broke,
    // rather than only its source range.
    expect(verdicts).toEqual({
      'take checks the queue and stops in two lock sections':
        'kill [][Next]_vars (WorkerApi line 52)',
      'Submit accepts after Stop': 'kill [][Next]_vars (WorkerApi line 52)',
      'Submit does not signal': 'kill AcceptedRuns',
      'Stop does not signal': 'kill deadlock',
    })
    const live = await checkMutant(spec, {
      name: 'no change',
      replace: [['EXTENDS Sequences', 'EXTENDS Sequences']],
    })
    expect(live.verdict).toBe('LIVE')
    const miss = await checkMutant(spec, {
      ...mutantsOf(spec)[3],
      expect: 'AcceptedRuns',
    })
    expect(miss.verdict).toBe('MISS')
    const stale = await checkMutant(spec, {
      name: 'gone',
      replace: [['no such text', '']],
    })
    expect(stale).toMatchObject({ verdict: 'stale', rule: 'stale' })
    // A spec named relative to the working directory, as on the command line,
    // still finds the modules beside it.
    const relative = await checkMutant(
      path.relative(process.cwd(), spec),
      mutantsOf(spec)[0],
    )
    expect(relative.verdict).toBe('kill')
  })

  it('judges each config mutant in testdata by its expect line', async () => {
    const spec = path.join(testdata, 'worker', 'Worker.tla')
    const verdicts: Record<string, string | undefined> = {}
    for (const model of configMutantsOf(spec)) {
      const mutant = configMutant(model)
      verdicts[mutant.name] =
        mutant.expect === undefined
          ? undefined
          : (await checkMutant(spec, mutant)).verdict
    }
    // A liveness counterexample that stops in its last state says so.
    const unfair = configMutantsOf(spec).find((m) =>
      m.config.endsWith('Worker-unfair.cfg'),
    )
    const stops = await checkMutant(spec, configMutant(unfair!))
    expect(stops.trace?.at(-1)).toBe('10. Stuttering')
    // An error checks nothing, so it is never a kill, and a mutant with no
    // expect line is left for the command to fail unchecked.
    expect(verdicts).toEqual({
      'Worker-error': 'ERROR',
      'Worker-live': 'LIVE',
      'Worker-miss': 'MISS',
      'Worker-unfair': 'kill',
      'Worker-unjudged': undefined,
    })
    // The testdata directory itself names the same mutants.
    expect(
      findConfigMutants(path.join(testdata, 'worker', 'testdata')),
    ).toEqual(configMutantsOf(spec))
  })

  it('judges each mutant only in a run that checks its config', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'aptre-tla-'))
    try {
      for (const name of ['Gate.tla', 'Gate.cfg', 'Gate-b.cfg'])
        fs.writeFileSync(path.join(dir, name), '')
      fs.writeFileSync(
        path.join(dir, 'Gate.mutants.json'),
        JSON.stringify([
          { name: 'base', replace: [] },
          { name: 'b', replace: [], config: 'Gate-b.cfg' },
          { name: 'gone', replace: [], config: 'Gate-gone.cfg' },
        ]),
      )
      const spec = path.join(dir, 'Gate.tla')
      const judged = (...configs: string[]) =>
        judgedMutants(
          spec,
          new Set(configs.map((c) => path.resolve(dir, c))),
        ).map((m) => m.name)
      // A mutant whose config is no model is judged wherever its spec is, so
      // it fails rather than going unchecked.
      expect(judged('Gate-b.cfg')).toEqual(['b', 'gone'])
      expect(judged('Gate.cfg')).toEqual(['base', 'gone'])
      expect(judged('Gate.cfg', 'Gate-b.cfg')).toEqual(['base', 'b', 'gone'])
    } finally {
      fs.rmSync(dir, { recursive: true, force: true })
    }
  })

  it('selects one spec when given its file', () => {
    const models = [
      ...findModels(path.join(testdata, 'mappicker', 'MapPicker.tla')),
    ]
    expect(models.map((m) => path.basename(m.config)).sort()).toEqual([
      'MapPicker-all.cfg',
      'MapPicker-rule.cfg',
    ])
  })

  it('reports each config that pairs with no spec', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'aptre-tla-'))
    try {
      const write = (name: string) => fs.writeFileSync(path.join(dir, name), '')
      fs.mkdirSync(path.join(dir, 'orphan'))
      for (const name of [
        'Gate.tla',
        'Gate.cfg',
        'Gate-one.cfg',
        'GateNoHandler.cfg',
        'Other.cfg',
        'orphan/Lone.cfg',
      ])
        write(name)
      const unmatched: string[] = []
      const report = (config: string, fix: string) =>
        unmatched.push(`${path.relative(dir, config)}: ${fix}`)
      const models = [...findModels(dir, report)]
      expect(models.map((m) => path.basename(m.config))).toEqual([
        'Gate-one.cfg',
        'Gate.cfg',
      ])
      expect(unmatched).toEqual([
        'GateNoHandler.cfg: name it Gate.cfg or Gate-<variant>.cfg',
        'Other.cfg: name it <Spec>.cfg or <Spec>-<variant>.cfg for a spec beside it: Gate',
        'orphan/Lone.cfg: no .tla spec is beside it',
      ])
      // A file target reports only itself.
      unmatched.length = 0
      expect([...findModels(path.join(dir, 'Gate.tla'), report)]).toHaveLength(
        2,
      )
      expect([
        ...findModels(path.join(dir, 'GateNoHandler.cfg'), report),
      ]).toEqual([])
      expect(unmatched).toEqual([
        'GateNoHandler.cfg: name it Gate.cfg or Gate-<variant>.cfg',
      ])
    } finally {
      fs.rmSync(dir, { recursive: true, force: true })
    }
  })

  it('refuses deadlock checking off unless the config says why', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'aptre-tla-'))
    try {
      fs.cpSync(path.join(testdata, 'reach'), dir, { recursive: true })
      const model = {
        spec: path.join(dir, 'Reach.tla'),
        config: path.join(dir, 'Reach.cfg'),
      }
      const explained = fs.readFileSync(model.config, 'utf8')
      expect(explained).toMatch(/^\\\* deadlock: /m)
      expect(await checkModel(model)).toMatchObject({ ok: true, states: 3 })
      // Without the reason the model fails unchecked, naming the fix.
      const bare = explained.replace(/^\\\*.*\n/gm, '')
      fs.writeFileSync(model.config, bare)
      const refused = await checkModel(model)
      expect(refused).toMatchObject({ ok: false, rule: 'deadlock', states: 0 })
      expect(refused.error).toMatch(/needs a \\\* deadlock: <reason> line/)
      // With deadlock checking left on the search runs, and here finds the
      // stop after shipping.
      fs.writeFileSync(model.config, bare.replace(/^CHECK_DEADLOCK.*\n/m, ''))
      const on = await checkModel(model)
      expect(on.ok).toBe(false)
      expect(on.states).toBeGreaterThan(0)
      expect(on.status).not.toBe('error')
    } finally {
      fs.rmSync(dir, { recursive: true, force: true })
    }
    // A PROPERTY catches the stops it rules out, so needs no reason.
    expect(
      unexplainedDeadlockOff('CHECK_DEADLOCK FALSE\nPROPERTY Progress\n'),
    ).toBeUndefined()
    expect(unexplainedDeadlockOff('CHECK_DEADLOCK TRUE\n')).toBeUndefined()
    expect(unexplainedDeadlockOff('  CHECK_DEADLOCK FALSE\n')).toBeDefined()
  })

  it('fails a stale chart until it is redrawn', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'aptre-tla-'))
    try {
      fs.cpSync(path.join(testdata, 'challenge'), dir, { recursive: true })
      const model = {
        spec: path.join(dir, 'ChallengeCard.tla'),
        config: path.join(dir, 'ChallengeCard-private.cfg'),
      }
      expect((await checkModel(model)).ok).toBe(true)
      const view = path.join(dir, 'ChallengeCard.view.ts')
      fs.writeFileSync(
        view,
        fs
          .readFileSync(view, 'utf8')
          .replace("'ten minutes pass'", "'the challenge expires'"),
      )
      const stale = await checkModel(model)
      expect(stale).toMatchObject({ ok: false, rule: 'chart' })
      expect(stale.error).toMatch(/is stale; run: aptre-tla chart /)
      fs.writeFileSync(chartOf(model), await drawChart(model, view))
      expect((await checkModel(model)).ok).toBe(true)
    } finally {
      fs.rmSync(dir, { recursive: true, force: true })
    }
  })
})
