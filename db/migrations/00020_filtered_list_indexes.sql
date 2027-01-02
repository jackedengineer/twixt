-- +goose Up
-- A list filtered to a value few rows have (failed verifications, bounced
-- emails, one type of event) read the project's whole history to fill a
-- page: the list index orders by date and knows nothing of the filter.
-- These hold the same order within each value, so a filtered page costs
-- what an unfiltered one does.
CREATE INDEX verifications_status_list_idx ON verifications (project_id, mode, status, created_at DESC, id DESC);
CREATE INDEX emails_status_list_idx ON emails (project_id, mode, status, created_at DESC, id DESC);
CREATE INDEX events_type_list_idx ON events (project_id, mode, type, created_at DESC, id DESC);

-- +goose Down
DROP INDEX events_type_list_idx;
DROP INDEX emails_status_list_idx;
DROP INDEX verifications_status_list_idx;
