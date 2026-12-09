-- Dropping the origins only narrows what replies may load: pages go back to
-- showing no image. Nothing else references the table.
DROP TABLE image_origins;
DROP FUNCTION protect_deleted_image_origins();
