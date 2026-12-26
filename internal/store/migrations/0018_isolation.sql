-- 0018_isolation: a network per project and data that must not be made again empty (L2-018, L3-005 §14,
-- ADR-068, ADR-071).

-- Projects made from here on have a row. It outlives its project until the network is removed, so it has no
-- foreign key. cidr is empty until the network is first needed.
CREATE TABLE project_networks (
  project TEXT PRIMARY KEY,
  cidr    TEXT NOT NULL DEFAULT ''
);

-- Resources that have been ready with data on their machine.
CREATE TABLE kept_data (
  resource_id TEXT PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE
);
INSERT INTO kept_data SELECT id FROM resources
WHERE kind IN ('database', 'cache', 'search', 'volume', 'bucket') AND observed_generation > 0;
