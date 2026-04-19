CREATE TABLE IF NOT EXISTS schemes (
  code                TEXT PRIMARY KEY,
  name                TEXT NOT NULL,
  amc                 TEXT NOT NULL,
  category            TEXT NOT NULL,
  scheme_category_raw TEXT,
  created_at          INTEGER NOT NULL,
  updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schemes_amc_cat ON schemes(amc, category);

CREATE TABLE IF NOT EXISTS nav_history (
  code TEXT NOT NULL,
  date TEXT NOT NULL,
  nav  REAL NOT NULL,
  PRIMARY KEY (code, date),
  FOREIGN KEY (code) REFERENCES schemes(code) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_nav_code_date ON nav_history(code, date DESC);

CREATE TABLE IF NOT EXISTS analytics_cache (
  code             TEXT NOT NULL,
  window           TEXT NOT NULL,
  payload_json     TEXT NOT NULL,
  computed_at      INTEGER NOT NULL,
  start_date       TEXT,
  end_date         TEXT,
  nav_points       INTEGER,
  rolling_periods  INTEGER,
  median_return    REAL,
  max_drawdown     REAL,
  status           TEXT,
  PRIMARY KEY (code, window)
);
CREATE INDEX IF NOT EXISTS idx_analytics_rank ON analytics_cache(window, median_return DESC);
CREATE INDEX IF NOT EXISTS idx_analytics_dd   ON analytics_cache(window, max_drawdown DESC);

CREATE TABLE IF NOT EXISTS sync_state (
  code          TEXT PRIMARY KEY,
  last_nav_date TEXT,
  last_sync_at  INTEGER,
  status        TEXT,
  error         TEXT,
  attempts      INTEGER DEFAULT 0,
  FOREIGN KEY (code) REFERENCES schemes(code) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS rl_events (
  ts_unix_ms INTEGER PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS pipeline_runs (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  kind           TEXT NOT NULL,
  started_at     INTEGER NOT NULL,
  finished_at    INTEGER,
  status         TEXT NOT NULL,
  schemes_done   INTEGER DEFAULT 0,
  schemes_failed INTEGER DEFAULT 0,
  message        TEXT
);
CREATE INDEX IF NOT EXISTS idx_pipeline_runs_started ON pipeline_runs(started_at DESC);
