-- Ownership survives withdrawal and a switch away from the offer's route.
CREATE INDEX service_offer_versions_by_model ON service_offer_versions (logical_model_id);
CREATE INDEX route_policy_versions_managed_model ON route_policy_versions (model_id)
    WHERE execution_policy_version_id IS NOT NULL;
