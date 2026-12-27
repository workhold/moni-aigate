-- Bound workbench reads by the selected model, exact immutable route and time.
CREATE INDEX request_records_offer_routing_samples ON request_records
    (model_id, route_revision, created_at DESC, id COLLATE "C", tenant_id COLLATE "C");
