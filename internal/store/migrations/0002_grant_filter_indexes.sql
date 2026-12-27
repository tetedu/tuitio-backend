-- Backs the sponsor / institution / status filters on GET /api/grants
-- (see Store.Grants / Store.GrantsPage), which otherwise sequentially scan
-- the grants table as it grows. Indexed independently, rather than as one
-- composite index, because each filter is optional and applied alone or in
-- any combination; Postgres can combine single-column index scans with a
-- bitmap AND when more than one filter is given.
CREATE INDEX IF NOT EXISTS grants_sponsor_idx ON grants (sponsor);
CREATE INDEX IF NOT EXISTS grants_institution_idx ON grants (institution);
CREATE INDEX IF NOT EXISTS grants_status_idx ON grants (status);
