// 讀取 tos-tool 的 stats --json，更新 src/lib/db-stats.json。
// 用法（在 site/ 底下）：bun run sync-stats
import { spawnSync } from 'node:child_process';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const siteDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = resolve(siteDir, '..');
const binRel = process.platform === 'win32' ? 'bin/tos-tool.exe' : 'bin/tos-tool';
const binPath = join(repoDir, binRel);
const dbPath = join(repoDir, 'data', 'tos.db');

if (!existsSync(binPath)) {
  console.error(`找不到 ${binRel}。先在 repo 根目錄執行：go build -o bin/tos-tool ./cmd/tos-tool`);
  process.exit(1);
}
if (!existsSync(dbPath)) {
  console.error('找不到 data/tos.db。');
  process.exit(1);
}

const res = spawnSync(binPath, ['stats', '--json', '--db', dbPath], { encoding: 'utf8' });
if (res.status !== 0) {
  console.error(res.error ?? res.stderr ?? 'tos-tool stats 失敗');
  process.exit(res.status || 1);
}

const raw = JSON.parse(res.stdout);
const meta = raw.meta ?? {};
const coverage = raw.enemy_family_coverage ?? {};

const outPath = join(siteDir, 'src', 'lib', 'db-stats.json');
let existingTeamSkills = 0;
if (existsSync(outPath)) {
  try {
    existingTeamSkills = JSON.parse(readFileSync(outPath, 'utf8')).teamSkills ?? 0;
  } catch {
    existingTeamSkills = 0;
  }
}

let teamSkills = raw.team_skills ?? existingTeamSkills;
if (!raw.team_skills && typeof Bun !== 'undefined') {
  try {
    const { Database } = await import('bun:sqlite');
    const sqlite = new Database(dbPath, { readonly: true });
    teamSkills = sqlite.query('SELECT COUNT(*) AS n FROM team_skills').get()?.n ?? existingTeamSkills;
    sqlite.close();
  } catch {
    // 保留既有的 teamSkills 值
  }
}

const stats = {
  cards: raw.cards,
  skills: raw.skills,
  stages: raw.stages,
  waves: raw.waves,
  aliases: raw.aliases,
  teamSkills,
  enemyCoveragePct: Number(coverage.pct?.toFixed(1) ?? 0),
  dbSizeBytes: raw.db_size_bytes,
  schemaVersion: meta.schema_version,
  scrapeFullAt: meta.scrape_full_at,
  forumLastCrawlAt: meta.forum_last_crawl_at
};

writeFileSync(outPath, JSON.stringify(stats, null, 2) + '\n');
console.log(`已更新 src/lib/db-stats.json`);
console.log(
  `  卡片 ${stats.cards} · 技能 ${stats.skills} · 關卡 ${stats.stages} · 覆蓋 ${stats.enemyCoveragePct}% · ${Math.round(stats.dbSizeBytes / 1e6)} MB · schema ${stats.schemaVersion}`
);
