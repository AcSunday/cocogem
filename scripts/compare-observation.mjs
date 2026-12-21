import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { availableParallelism, loadavg, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const base = '568292fbc0ae060208b4bb2064d9a7829c18c788';
const root = resolve(import.meta.dirname, '..');
const scratch = realpathSync(mkdtempSync(join(tmpdir(), 'cocogem-observation-')));
const engine = 'internal/app/engine';
const rounds = 5;
const checks = [
  'ObservationBaseline',
  'ObservationRequestTracksDispatchOptions',
  'SingleTurnPromoteAndRelayA2AConvergesInOneRound',
  'RelayA2APingPongWhenReviewerRequestsChanges',
  'IndependentHandoffsRunInParallel',
  'ResumedFailureAutoSealsAndOpensFreshSession',
  'UsageTurnAccumulatesAndNativeAssigns',
  'SubmitHandoffIsDurableAndIdempotent',
  'ReworkLimitLiveTaskBudgetAdjustmentAndUnlimited',
];

function run(cwd, file, args) {
  return execFileSync(file, args, { cwd, encoding: 'utf8', stdio: 'pipe', maxBuffer: 4 << 20 }).trim();
}

function build(cwd, label) {
  const log = run(cwd, 'go', ['test', '-v', '-tags=integration', '-count=2',
    '-run=^Test(' + checks.join('|') + ')$', './' + engine]);
  for (const check of checks) {
    if (log.split('--- PASS: Test' + check + ' ').length !== 3) throw Error('Missing ' + check + ' for ' + label);
  }
  const bin = join(scratch, label);
  const Replace = {};
  function instrument(path, anchor, replacement, appended = '') {
    const input = join(cwd, path);
    const source = readFileSync(input, 'utf8');
    if (source.split(anchor).length !== 2) throw Error('Missing or ambiguous timing point in ' + path);
    const output = bin + '-' + path.split('/').at(-1);
    writeFileSync(output, source.replace(anchor, replacement) + appended);
    Replace[input] = output;
  }
  for (const [file, method, metric] of [
    ['run_admission', 'admitRun', 'Admission'],
    ['step_prepare', 'prepareStepAttempt', 'Preparation'],
    ['step_settle', 'settleStep', 'Settlement'],
    ['settlement', 'finish', 'Finish'],
  ]) {
    const anchor = new RegExp('^func \\(e \\*Engine\\) ' + method + '\\(.*\\{', 'gm');
    instrument(engine + '/' + file + '.go', anchor,
      '$&\n defer func(start time.Time) { probe' + metric + ' = time.Since(start) }(time.Now())',
      '\nvar probe' + metric + ' time.Duration\n');
  }
  instrument('internal/storage/sqlite/store.go', 's.notifyMu.Lock()\n\tclose(s.changed)',
    'probeCommits.Add(1)\n\t$&', `
var probeCommits atomic.Int64
func (s *Store) ProbeSize(ctx context.Context) (int64, int64, error) {
    var n int64
    err := s.readerDB.QueryRowContext(ctx,
        "SELECT (page_count-freelist_count)*page_size FROM pragma_page_count, pragma_freelist_count, pragma_page_size").Scan(&n)
    return probeCommits.Load(), n, err
}
`);
  instrument(engine + '/performance_observation_baseline_test.go', 'func TestObservationPerformance(', '$&', `
func init() {
    overlayTimingProbe = func(ctx context.Context, db *store.Store) (observationTimings, int64, int64, error) {
        timings := observationTimings{probeAdmission, probePreparation, probeSettlement, probeFinish, 0}
        probeAdmission, probePreparation, probeSettlement, probeFinish = 0, 0, 0, 0
        writes, bytes, err := db.ProbeSize(ctx)
        return timings, writes, bytes, err
    }
}
`);
  writeFileSync(bin + '.json', JSON.stringify({ Replace }));
  run(cwd, 'go', ['test', '-c', '-tags=integration', '-overlay=' + bin + '.json', '-o', bin, './' + engine]);
  return () => {
    const log = run(cwd, bin, ['-test.v', '-test.run=^TestObservationPerformance$']);
    const payload = log.match(/D0A (\{.*\})/m);
    if (!payload) throw Error('No timing output for ' + label);
    const result = JSON.parse(payload[1]);
    if (result.series.length !== 100 || result.warmup !== 5 || result.commits <= 0 || result.bytes <= 0) {
      throw Error('Incomplete measurements for ' + label);
    }
    return result;
  };
}

function summarize(runs) {
  const times = {};
  for (const field of ['Admission', 'Preparation', 'Settlement', 'Finish', 'Wall']) {
    const values = runs.map(({ series }) => {
      const samples = series.map(s => s[field]).sort((a, b) => a - b);
      if (!samples.every(s => Number.isFinite(s) && s > 0)) throw Error('Missing ' + field + ' timing');
      return samples[Math.ceil(samples.length * 0.95) - 1] / 1e6;
    }).sort((a, b) => a - b);
    times[field] = { median: values[Math.floor(rounds / 2)], min: values[0], max: values.at(-1) };
  }
  const mean = key => runs.reduce((sum, r) => sum + r[key] / r.series.length, 0) / runs.length;
  return { p95_ms: times, commits_per_attempt: mean('commits'), db_growth_bytes_per_attempt: mean('bytes') };
}

try {
  const original = join(scratch, 'original');
  mkdirSync(original);
  const archive = join(scratch, 'base.tar');
  run(root, 'git', ['archive', '--output=' + archive, base, 'go.mod', 'go.sum', 'internal', 'skills']);
  run(original, 'tar', ['-xf', archive]);
  for (const test of ['observation_baseline_test.go', 'performance_observation_baseline_test.go']) {
    copyFileSync(join(root, engine, test), join(original, engine, test));
  }
  const before = build(original, 'base');
  const after = build(root, 'working');
  const a = [], b = [];
  const load = loadavg();
  for (let i = 0; i < rounds; i++) {
    a.push(before());
    b.push(after());
  }
  const baseline = summarize(a), working = summarize(b);
  const blocked = ['Admission', 'Settlement', 'Finish'].filter(field => {
    const previous = baseline.p95_ms[field].median;
    const next = working.p95_ms[field].median;
    return next > previous * 1.1 && next - previous > 5;
  });
  console.log(JSON.stringify({
    base, working_head: run(root, 'git', ['rev-parse', 'HEAD']),
    dirty: Boolean(run(root, 'git', ['status', '--porcelain'])),
    toolchain: run(root, 'go', ['version']), cpus: availableParallelism(), load,
    behavior: 'matched', checks, rounds, samples: 100, warmup: 5, parallelism: 1, baseline, working, blocked,
  }, null, 2));
  if (blocked.length) process.exitCode = 1;
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
