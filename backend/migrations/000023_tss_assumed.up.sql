-- A ride's heart-rate load computed on an assumed threshold (#1955): the rider
-- has not entered one, so the zones' stand-in (92 % of the hardest plausible
-- pulse) was used. The pages say "geschätzt"; entering a threshold recomputes.
ALTER TABLE activities ADD COLUMN tss_assumed BOOLEAN NOT NULL DEFAULT false;
