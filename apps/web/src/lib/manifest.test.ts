import { describe, expect, it } from 'vitest';
import { blankManifest, manifestFromToml, manifestToJSON, manifestToToml } from './manifest';
import { makeManifest } from '../test/fixtures';

describe('manifestToToml', () => {
  it('writes the authored [lab] / [schedule] / [[problem]] shape with bare datetimes', () => {
    const toml = manifestToToml(makeManifest());

    expect(toml.startsWith('[lab]\nid = "perflab"\nname = "Perf Lab"\n')).toBe(true);
    expect(toml).toContain('[schedule]\nvisible = 2026-12-01T00:00:00+08:00\nopen = 2026-12-02T00:00:00+08:00\nclose = 2026-12-21T23:59:00+08:00\n');
    expect(toml.match(/^\[\[problem\]\]$/gm)).toHaveLength(2);
    expect(toml.match(/^\[problem\.submit\]$/gm)).toHaveLength(2);
    expect(toml.match(/^\[\[problem\.metric\]\]$/gm)).toHaveLength(3);
    expect(toml).toContain('[problem.quota]\ndaily = 10\nfree = ["build_failed"]\n');
    expect(toml).toContain('[problem.board]\nrank_by = "speedup"\npick = true\nrank_all = true\n');
    // Only p1 overrides its schedule, and only the close time.
    expect(toml.match(/^\[problem\.schedule\]$/gm)).toHaveLength(1);
    expect(toml).toContain('[problem.schedule]\nclose = 2026-12-14T23:59:00+08:00\n');
    // Multi-line descriptions stay readable; quotes are escaped.
    expect(toml).toContain('description = """\n## 实验简介\n材料包见 \\"README\\"。\n"""');
    // No JSON key names leak into the file.
    expect(toml).not.toMatch(/problems|metrics/);
  });

  it('refuses a time without an offset instead of writing it', () => {
    const manifest = makeManifest();
    manifest.schedule.open = '2026-12-02 00:00';

    expect(() => manifestToToml(manifest)).toThrow('schedule.open');
  });
});

describe('manifestFromToml', () => {
  it('reads back exactly what manifestToToml wrote', () => {
    const manifest = makeManifest();

    expect(manifestFromToml(manifestToToml(manifest))).toEqual(manifest);
  });

  it('keeps materials on the lab and its problems through TOML and JSON', () => {
    const manifest = makeManifest();
    manifest.lab.materials = ['perflab.zip'];
    manifest.problems[0].materials = ['w1.zip'];

    const toml = manifestToToml(manifest);
    expect(toml).toContain('materials = ["perflab.zip"]');
    expect(toml).toContain('materials = ["w1.zip"]');
    expect(manifestFromToml(toml)).toEqual(manifest);

    const body = JSON.parse(manifestToJSON(manifest));
    expect(body.lab.materials).toEqual(['perflab.zip']);
    expect(body.problems[0].materials).toEqual(['w1.zip']);
    expect(body.problems[1].materials).toBeUndefined();
  });

  it('keeps late windows on the lab and its problems through TOML and JSON', () => {
    const manifest = makeManifest();
    manifest.schedule.late_close = '2026-12-28T23:59:00+08:00';
    // p2 overrides nothing else, so its [problem.schedule] exists only for this.
    manifest.problems[1].schedule = { late_close: '2026-12-21T23:59:00+08:00' };

    const toml = manifestToToml(manifest);
    expect(toml).toContain('[problem.schedule]\nlate_close = 2026-12-21T23:59:00+08:00\n');
    expect(manifestFromToml(toml)).toEqual(manifest);

    const body = JSON.parse(manifestToJSON(manifest));
    expect(body.schedule.late_close).toBe('2026-12-28T23:59:00+08:00');
    expect(body.problems[1].schedule).toEqual({ late_close: '2026-12-21T23:59:00+08:00' });
    expect(JSON.parse(manifestToJSON(makeManifest())).schedule).not.toHaveProperty('late_close');
  });

  it('keeps a pass metric and defaults it to ranking passed first', () => {
    const manifest = makeManifest();
    manifest.problems[0].metrics = [{ id: 'passed', name: '通过', sort: 'desc', unit: '', kind: 'pass' }];
    manifest.problems[0].board.rank_by = 'passed';
    const toml = manifestToToml(manifest);
    expect(toml).toContain('kind = "pass"');
    expect(manifestFromToml(toml)).toEqual(manifest);
    const handWritten = toml.replace('sort = "desc"\nkind = "pass"', 'kind = "pass"');
    expect(manifestFromToml(handWritten).problems[0].metrics[0]).toEqual({ id: 'passed', name: '通过', sort: 'desc', unit: '', kind: 'pass' });
    expect(() => manifestFromToml(toml.replace('kind = "pass"', 'kind = "bool"'))).toThrow('kind');
  });

  it('reads a hand-written file, defaulting what it leaves out', () => {
    const manifest = manifestFromToml(`
[lab]
id = "perflab"
name = "Perf Lab"

[schedule]
open = 2026-12-02T00:00:00+08:00
close = 2026-12-21T23:59:00+08:00

[[problem]]
id = "p1"
name = "Edge"

[problem.submit]
files = ["kernel.c"]

[[problem.metric]]
id = "speedup"
name = "Speedup"
sort = "desc"
`);

    expect(manifest.schedule).toEqual({ visible: '', open: '2026-12-02T00:00:00+08:00', close: '2026-12-21T23:59:00+08:00' });
    expect(manifest.problems).toHaveLength(1);
    expect(manifest.problems[0].submit).toEqual({ files: ['kernel.c'], max_size: '' });
    expect(manifest.problems[0].metrics).toEqual([{ id: 'speedup', name: 'Speedup', sort: 'desc', unit: '' }]);
    expect(manifest.problems[0].board).toEqual({ rank_by: '', pick: false, rank_all: null });
    expect(manifest.problems[0].schedule).toEqual({});
  });

  it('rejects keys the manifest does not have', () => {
    expect(() => manifestFromToml('[lab]\nid = "x"\n\n[[problem]]\nid = "p1"\nvisible = 2026-12-02T00:00:00+08:00\n')).toThrow(
      'problem[0].visible'
    );
    expect(() => manifestFromToml('[lab]\nid = "x"\n\n[[problems]]\nid = "p1"\n')).toThrow('problems');
  });

  it('rejects a datetime without a time zone', () => {
    expect(() => manifestFromToml('[schedule]\nopen = 2026-12-02T00:00:00\n')).toThrow('schedule.open');
  });
});

describe('manifestToJSON', () => {
  it('leaves out unset times, which the API cannot decode as empty strings', () => {
    const manifest = blankManifest();
    manifest.schedule = { visible: '', open: '2026-12-02T00:00:00+08:00', close: '2026-12-21T23:59:00+08:00' };

    const body = JSON.parse(manifestToJSON(manifest));

    expect(body.schedule).toEqual({ open: '2026-12-02T00:00:00+08:00', close: '2026-12-21T23:59:00+08:00' });
    expect(body.problems[0].schedule).toEqual({});
    expect(Object.keys(body)).toEqual(['lab', 'schedule', 'problems']);
  });
});
