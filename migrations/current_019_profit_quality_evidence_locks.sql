DO $$
DECLARE
    business_schema text := current_schema();
    guard_name text;
BEGIN
    FOREACH guard_name IN ARRAY ARRAY['profit_offer_dispatch_guard', 'quality_evidence_withdrawal_guard'] LOOP
        EXECUTE format('ALTER FUNCTION %I.%I() SECURITY DEFINER SET search_path TO pg_catalog,%I,pg_temp',
                       business_schema,guard_name,business_schema);
        EXECUTE format('REVOKE ALL ON FUNCTION %I.%I() FROM PUBLIC',business_schema,guard_name);
    END LOOP;
END $$;
