-- Rides on a trainer (#1954): the device's sub-sport, and whether the ride was
-- indoors (the device said so, or it recorded neither a position nor a
-- distance). An indoor ride counts by time, heart rate and load, never by km
-- or speed.
ALTER TABLE activities
    ADD COLUMN indoor BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN sub_sport TEXT;

-- Rides uploaded before this. A distance of 0 with neither a position nor a
-- speed in the samples was never measured: it becomes "none".
UPDATE activities a SET distance_meters = NULL
WHERE a.distance_meters = 0
  AND NOT EXISTS (
      SELECT 1 FROM samples s
      WHERE s.activity_id = a.id AND (s.lat IS NOT NULL OR s.speed_mps > 0)
  );

UPDATE activities a SET indoor = true
WHERE a.distance_meters IS NULL
  AND NOT EXISTS (SELECT 1 FROM samples s WHERE s.activity_id = a.id AND s.lat IS NOT NULL);
