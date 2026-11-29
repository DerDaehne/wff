-- Distances set to NULL by the up migration stay NULL: their 0 was never measured.
ALTER TABLE activities
    DROP COLUMN sub_sport,
    DROP COLUMN indoor;
