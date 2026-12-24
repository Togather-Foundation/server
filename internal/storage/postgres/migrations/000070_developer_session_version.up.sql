ALTER TABLE developers ADD COLUMN session_version bigint NOT NULL DEFAULT 1;

-- Keys belonging to previously inactive accounts must remain revoked after reactivation.
UPDATE api_keys AS k
SET is_active = false
FROM developers AS d
WHERE k.developer_id = d.id AND NOT d.is_active AND k.is_active;
