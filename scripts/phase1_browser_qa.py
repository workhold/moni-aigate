#!/usr/bin/env python3
"""Isolated Chrome acceptance driver with sanitized screenshot/DOM evidence.

Secrets are read from protected files and inserted through CDP Input.insertText.
They are never included in expressions, output, screenshots requested for secret
dialogs, or the JSON evidence. Preview runs are marked PREVIEW, not PASS.
"""

from __future__ import annotations

import argparse
import base64
import datetime as dt
import hashlib
import hmac
import io
import json
import os
import pathlib
import re
import secrets
import shutil
import socket
import struct
import subprocess
import tempfile
import tarfile
import time
import urllib.parse
import urllib.request
import uuid

CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
VIEWPORTS = (("desktop", 1440, 1000), ("mobile390", 390, 844))
REQUEST_LOOKUP_RESULT = '[data-testid="platform-request-lookup-result"]'
REQUEST_RECONCILIATION_LINK = REQUEST_LOOKUP_RESULT + ' a[href^="/platform/reconciliations?"]'
EXACT_RECONCILIATION = '[data-testid="exact-reconciliation"]'
RECONCILIATION_ACTIONS = EXACT_RECONCILIATION + ' .reconciliation-actions'
GATEWAY_PROBE_HISTORY = '[data-testid="gateway-probe-history-dialog"]'
CHANNEL_REQUEST_HISTORY = '[data-testid="channel-request-history-dialog"]'
CHANNEL_REQUEST_HISTORY_ROW = '[data-testid="channel-request-history-row"]'
GATEWAY_BOUNDARY_MARKER = "AIGATELEGACYBOUNDARY"
CHANNEL_IMPACT = '[data-testid="channel-impact-dialog"]'
SUPPLY_WORKBENCH = '[data-testid="supply-execution-workbench"]'
SUPPLY_CHANNEL_SELECT = '[data-testid="supply-execution-channel-select"]'
SUPPLY_DETAIL = '[data-testid="supply-execution-detail"]'
SUPPLY_REFRESH = '[data-testid="supply-execution-refresh"]'

# 041-P1: the direct-only, test-only K3-Dynamic product is seeded as a database
# fixture (management writes for offers are intentionally not exposed yet) and
# then verified through the real public pricing page, real inference echo, and
# the customer request detail. Fixture data is not management-API or
# commercial-qualification evidence.
K3_MODEL_NAME = "k3-dynamic"
K3_PRIMARY_MODEL = "deepseek-chat"
K3_SECONDARY_MODEL = "glm-4.7-air"


def wire_now() -> str:
    return dt.datetime.now(dt.timezone.utc).replace(microsecond=123000).isoformat().replace("+00:00", "Z")


def parse_reconciliation_deadline(value: str) -> dt.datetime:
    # Go and PostgreSQL omit trailing fractional zeros. Python 3.9's
    # fromisoformat accepts only three or six fractional digits.
    fraction = ".%f" if "." in value else ""
    return dt.datetime.strptime(value, f"%Y-%m-%dT%H:%M:%S{fraction}%z")


def phase1_fixture_psql(sql: str) -> None:
    schema = os.environ.get("PHASE1_DATABASE_SCHEMA", "")
    dsn = os.environ.get("TEST_DATABASE_URL", "")
    if dsn != "postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable":
        raise RuntimeError("browser fixture requires the dedicated 55439 database")
    if schema and not re.fullmatch(r"phase1qa_[0-9]+_[0-9]+", schema):
        raise RuntimeError("invalid isolated browser schema")
    prefix = f'SET search_path TO "{schema}";\n' if schema else ""
    subprocess.run(["psql", dsn, "-v", "ON_ERROR_STOP=1", "-c", prefix + sql], text=True, check=True)


def k3_disclosure_sql(ids: dict, model_id: str, tenant_id: str, price_id: str, binding_ids: list[str]) -> str:
    # Runtime economics DTOs enforce canonical UUID identity on every policy,
    # offer, and route reference; the fixture must satisfy the same contract as
    # PublishServiceOffer.
    digest = hashlib.sha256("\n".join(sorted(binding_ids)).encode()).hexdigest()
    admin = "(SELECT id FROM users WHERE platform_role='admin' AND status='active' ORDER BY created_at LIMIT 1)"
    return f"""INSERT INTO tenant_model_grants(tenant_id,model_id) VALUES('{tenant_id}','{model_id}');
INSERT INTO fx_policy_versions(id,valuation_currency,source,quoted_at,valid_until,created_by)
 VALUES('{ids['fx']}','CNY','phase1-k3-fixture',clock_timestamp()-interval '1 hour',clock_timestamp()+interval '24 hours',{admin});
INSERT INTO task_policy_versions(id,logical_model_id,taxonomy_version,default_task_class,allowed_hints,class_candidates,unknown_action,created_by)
 SELECT '{ids['task']}','{model_id}','task-v1','coding_non_reasoning','{{}}',
  jsonb_build_object('coding_non_reasoning',jsonb_agg(b.physical_model_id ORDER BY b.physical_model_id),'unknown','[]'::jsonb),'deny',{admin}
 FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id='{model_id}' AND p.revision=1;
INSERT INTO quality_policy_versions(id,logical_model_id,suite_version,metric,direction,threshold_micro,min_sample_count,min_confidence_lower_bound_micro,max_age_seconds,created_by)
 VALUES('{ids['quality']}','{model_id}','suite-v1','answer_score','higher_is_better',800000,10,800000,86400,{admin});
INSERT INTO execution_policy_versions(id,created_by) VALUES('{ids['execution']}',{admin});
INSERT INTO economics_policy_versions(id,valuation_currency,fx_policy_version_id,min_margin_rate,created_by)
 VALUES('{ids['economics']}','CNY','{ids['fx']}',0,{admin});
INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES('{ids['disclosure']}','disclosure',$j${{
 "format":"k3_dynamic_rules_v1","product":"k3-dynamic",
 "statement":"多模型动态服务：并非固定 K3；请求由下列已公布候选实际承载。",
 "scenario":"coding_non_reasoning",
 "candidates":[{{"upstream_model":"deepseek-chat","label":"DeepSeek Chat","note":"首选","primary":true}},{{"upstream_model":"glm-4.7-air","label":"GLM 4.7 Air","note":"备选","primary":false}}],
 "rules":[{{"when":"任务是「编码（非推理）」","target":"deepseek-chat"}},{{"when":"首选候选熔断或不可用","target":"glm-4.7-air"}}],
 "quality_floor":{{"suite_version":"suite-v1","metric":"answer_score","direction":"higher_is_better","threshold_micro":800000}},
 "settlement":"fixed_full_reservation","cache":"disabled","max_outer_attempts":1,"degradation":"none","reasoning":"rejected"}}$j$::jsonb,{admin});
INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES('{ids['transparency']}','transparency','{{"actual_model":"disclosed-candidates"}}'::jsonb,{admin});
INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
 SELECT '{ids['evidence_a']}',b.physical_model_id,b.channel_id,b.channel_version_id,m.profile_version,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',900000,0,900000,100,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 hour','evidence:k3-browser-a',{admin},clock_timestamp()-interval '1 minute'
 FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id JOIN models m ON m.id=p.model_id WHERE p.model_id='{model_id}' AND p.revision=1 AND b.upstream_model='deepseek-chat';
INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
 SELECT '{ids['evidence_b']}',b.physical_model_id,b.channel_id,b.channel_version_id,m.profile_version,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',850000,0,850000,100,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 hour','evidence:k3-browser-b',{admin},clock_timestamp()-interval '1 minute'
 FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id JOIN models m ON m.id=p.model_id WHERE p.model_id='{model_id}' AND p.revision=1 AND b.upstream_model='glm-4.7-air';
INSERT INTO route_policy_versions(id,model_id,revision,cost_mode,unknown_cost_policy,release_intent,scoring,stickiness,execution_policy_version_id)
 VALUES('{ids['route2']}','{model_id}',2,'cost_first','deny','test_only','{{"auto":false,"allow_degradation":false}}','{{"enabled":true,"max_age_s":900,"break_on":["quality","cost","health"]}}','{ids['execution']}');
INSERT INTO model_bindings(id,route_policy_version_id,channel_id,channel_version_id,upstream_model,physical_model_id,priority,weight,max_inflight,quality_evidence_id)
 SELECT '{binding_ids[0]}','{ids['route2']}',b.channel_id,b.channel_version_id,b.upstream_model,b.physical_model_id,1,1,4,'{ids['evidence_a']}'
 FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id='{model_id}' AND p.revision=1 AND b.upstream_model='deepseek-chat';
INSERT INTO model_bindings(id,route_policy_version_id,channel_id,channel_version_id,upstream_model,physical_model_id,priority,weight,max_inflight,quality_evidence_id)
 SELECT '{binding_ids[1]}','{ids['route2']}',b.channel_id,b.channel_version_id,b.upstream_model,b.physical_model_id,1,1,4,'{ids['evidence_b']}'
 FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id='{model_id}' AND p.revision=1 AND b.upstream_model='glm-4.7-air';
UPDATE models SET active_revision=2 WHERE id='{model_id}';
INSERT INTO service_offer_versions(id,logical_model_id,kind,profile_version_id,price_version_id,route_policy_version_id,disclosure_version_id,task_policy_version_id,quality_policy_version_id,economics_version_id,transparency_policy_version_id,execution_policy_version_id,allowed_candidate_digest,savings_reference_version_id,approval_evidence_id,created_by)
 VALUES('{ids['offer']}','{model_id}','branded_dynamic',(SELECT profile_version FROM models WHERE id='{model_id}'),'{price_id}','{ids['route2']}','{ids['disclosure']}','{ids['task']}','{ids['quality']}','{ids['economics']}','{ids['transparency']}','{ids['execution']}',decode('{digest}','hex'),NULL,'approval:k3-browser',{admin});
INSERT INTO service_offer_states(offer_version_id,state,revision,updated_by) VALUES('{ids['offer']}','test_active',1,{admin});
"""


def phase1_fixture_psql_value(sql: str) -> str:
    schema = os.environ.get("PHASE1_DATABASE_SCHEMA", "")
    dsn = os.environ.get("TEST_DATABASE_URL", "")
    if dsn != "postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable":
        raise RuntimeError("browser fixture requires the dedicated 55439 database")
    if schema and not re.fullmatch(r"phase1qa_[0-9]+_[0-9]+", schema):
        raise RuntimeError("invalid isolated browser schema")
    prefix = f'SET search_path TO "{schema}";\n' if schema else ""
    # Keep fixture data out of process arguments and error messages.
    result = subprocess.run(["psql", dsn, "-XqAt", "-v", "ON_ERROR_STOP=1"],
                            input=prefix + sql, text=True, check=True, capture_output=True)
    return result.stdout.strip()


def seed_k3_dynamic(browser: "Browser", tenant_id: str, group_id: str) -> dict:
    # Idempotent: a previous attempt may have fully seeded the product. The
    # disclosure SQL runs as one atomic psql script, so an existing model row
    # always means a complete test_active offer.
    for row in browser.api("/api/platform/models")["data"]:
        if row.get("public_name") == K3_MODEL_NAME:
            model_id = str(row["id"])
            phase1_fixture_psql(f"INSERT INTO tenant_model_grants(tenant_id,model_id) VALUES('{tenant_id}','{model_id}') ON CONFLICT DO NOTHING;")
            return {"model_id": model_id, "offer_revision": int(row["active_revision"]), "primary": K3_PRIMARY_MODEL, "resumed": True}
    # The cheaper disclosed primary must bind the healthy mock candidate (b);
    # candidate a answers reject_429 by default and only the unused alternative
    # may sit on it.
    mapping = (("a", K3_SECONDARY_MODEL, "phase1-a-secret", "900000"), ("b", K3_PRIMARY_MODEL, "phase1-b-secret", "200000"))
    channel_a = channel_b = ""
    for candidate, upstream, secret, _ in mapping:
        channel = browser.api("/api/platform/channels", "POST", {"name": f"mock-k3-{upstream}-{candidate}-{uuid.uuid4().hex[:8]}", "base_url": f"http://phase1-mock-upstream:8090/c/{candidate}/v1", "provider": "openai", "data_region": "global", "secret": secret, "allowed_cidrs": ["172.16.0.0/12"]})["data"]
        if candidate == "a":
            channel_a = str(channel["id"])
        else:
            channel_b = str(channel["id"])
    profile = {"protocol": "openai_chat", "version": "prof-" + uuid.uuid4().hex, "model": K3_MODEL_NAME, "input_token_upper_bound": 100, "context_limit": 120, "output_limit": 20, "default_output_limit": 8, "output_limit_field": "max_tokens", "usage_semantics": "final"}
    model = browser.api("/api/platform/models", "POST", {"public_name": K3_MODEL_NAME, "protocol": "openai_chat", "context_limit": 120, "output_limit": 20, "default_output_limit": 8, "input_token_upper_bound": 100, "profile": profile})["data"]
    model_id = str(model["id"])
    row = next(item for item in browser.api("/api/platform/models")["data"] if str(item["id"]) == model_id)
    revision = int(row["active_revision"])
    channel_list = browser.api("/api/platform/channels")["data"]
    revisions = {str(item["id"]): int(item.get("management_revision", 0)) for item in channel_list}
    bindings = [
        {"channel_id": channel_b, "upstream_model": K3_PRIMARY_MODEL, "priority": 1, "weight": 1, "max_inflight": 4, "expose_to_customer": True},
        {"channel_id": channel_a, "upstream_model": K3_SECONDARY_MODEL, "priority": 1, "weight": 1, "max_inflight": 4, "expose_to_customer": True},
    ]
    browser.api(f"/api/platform/models/{model_id}/bindings", "PUT", {"expected_revision": revision, "bindings": bindings, "cost_policy": {"mode": "manual", "unknown_cost_policy": "allow"}})
    for channel_id, upstream, input_rate in ((channel_b, K3_PRIMARY_MODEL, "200000"), (channel_a, K3_SECONDARY_MODEL, "900000")):
        time.sleep(0.6)
        browser.api("/api/platform/cost-versions", "POST", {"operation_id": str(uuid.uuid4()), "channel_id": channel_id, "upstream_model": upstream, "schema_id": str(row["schema_id"]), "schema_digest": str(row["schema_digest"]), "variant_key": "default", "basis": "contract", "input_rate": input_rate, "output_rate": input_rate, "effective_at": wire_now(), "expected_channel_revision": str(revisions[channel_id])})
    time.sleep(0.6)
    price = browser.api("/api/platform/price-versions", "POST", {"operation_id": str(uuid.uuid4()), "model_id": model_id, "schema_id": str(row["schema_id"]), "schema_digest": str(row["schema_digest"]), "variant_key": "default", "input_rate": "1000000", "output_rate": "1000000", "effective_at": wire_now()})["data"]
    default_price_id = str(price["result"]["id"])
    # The tenant sits in a price group, so Reserve selects the compiled group
    # version and the offer must pin exactly that version.
    time.sleep(0.6)
    compiled = browser.api(f"/api/platform/price-groups/{group_id}/price-versions/compile", "POST", {"operation_id": str(uuid.uuid4()), "multiplier": "1", "model_ids": [model_id], "effective_at": wire_now(), "expected_base_version_ids": {model_id: default_price_id}})["data"]
    price_id = str(next(item for item in compiled["result"]["items"] if str(item["model_id"]) == model_id)["price_version_id"])
    publication = browser.api(f"/api/platform/models/{model_id}/publication")["data"]
    updated = browser.api(f"/api/platform/models/{model_id}/publication", "PUT", {"expected_revision": str(publication["public_revision"]), "public_visible": True})["data"]
    if not updated.get("public_visible"):
        raise RuntimeError("k3-dynamic public visibility did not take effect")
    binding_ids = [str(uuid.uuid4()), str(uuid.uuid4())]
    ids = {name: str(uuid.uuid4()) for name in ("fx", "task", "quality", "execution", "economics", "disclosure", "transparency", "evidence_a", "evidence_b", "route2", "offer")}
    phase1_fixture_psql(k3_disclosure_sql(ids, model_id, tenant_id, price_id, binding_ids))
    return {"model_id": model_id, "offer_revision": 2, "primary": K3_PRIMARY_MODEL}


def seed_gateway_probe_history(browser: "Browser", mock_config: pathlib.Path, *, with_impact: bool = False) -> dict:
    channel_name = "qa-gateway-trial-history-" + uuid.uuid4().hex[:10]
    secret = json.loads(mock_config.read_text())["candidates"]["b"]["secret"]
    created = browser.api("/api/platform/channels", "POST", {
        "name": channel_name, "base_url": "http://phase1-mock-upstream:8090/c/b/v1",
        "channel_kind": "new_api" if with_impact else "openai_compatible_gateway", "secret": secret, "allowed_cidrs": ["172.16.0.0/12"],
    })["data"]
    channel = str(uuid.UUID(created["id"]))
    old_version = str(uuid.UUID(created["channel_version_id"]))
    patch = {"data_region": "global"}
    impact = {}
    if with_impact:
        model_name = "qa-impact-" + uuid.uuid4().hex[:10]
        model_id = browser.api("/api/platform/models", "POST", {
            "public_name": model_name, "protocol": "openai_chat", "context_limit": 8192,
            "output_limit": 2048, "default_output_limit": 512, "supports_tools": False,
        })["data"]["id"]
        binding = {"channel_id": channel, "upstream_model": "glm-4.7-air", "priority": 0, "weight": 1, "max_inflight": 5}
        revision = browser.api(f"/api/platform/models/{model_id}/bindings", "PUT", {
            "expected_revision": 0, "bindings": [binding],
        })["data"]["revision"]
        rotated = browser.api(f"/api/platform/channels/{channel}/credential-pool", "PUT", {
            "expected_version": old_version, "members": [{"secret": uuid.uuid4().hex, "label": "qa-rotation", "weight": 1, "max_inflight": 5}],
        })["data"]
        impact = {"model_id": model_id, "model_name": model_name, "binding": binding, "revision": revision, "middle": rotated["current_version"]}
        patch = {"data_region": "cn", "base_url": "http://phase1-mock-upstream:8090/c/a/v1", "allowed_cidrs": ["172.16.0.0/12"]}
    updated = browser.api(f"/api/platform/channels/{channel}", "PATCH", patch)["data"]
    current_version = str(uuid.UUID(updated["channel_version_id"]))
    if current_version == old_version:
        raise RuntimeError("trial history fixture did not create a second channel version")
    actor = str(uuid.UUID(browser.api("/api/me")["data"]["user"]["id"]))
    old_discovery, current_discovery, passed, failed, pending = (str(uuid.uuid4()) for _ in range(5))
    # The isolated generation mock does not serve model directory GETs. Seed
    # completed discovery facts against real saved versions and credentials.
    phase1_fixture_psql(f"""BEGIN;
WITH targets(id,version_id) AS (VALUES ('{old_discovery}','{old_version}'), ('{current_discovery}','{current_version}'))
INSERT INTO channel_model_discoveries(id,actor,channel_id,channel_version_id,credential_id,format,bindings)
 SELECT t.id,'{actor}',v.channel_id,v.channel_version_id,v.credential_id,'openai','[]'::jsonb
 FROM targets t JOIN channel_version_credentials v ON v.channel_version_id=t.version_id
 WHERE v.channel_id='{channel}' AND v.position=1;
INSERT INTO channel_model_discovery_results(discovery_id,status,model_ids,pages) VALUES
 ('{old_discovery}','completed','["glm-4.7-air"]',1),
 ('{current_discovery}','completed','["chat","deepseek-chat"]',1);
INSERT INTO gateway_onboarding_probes(id,actor,discovery_id,upstream_model,output_limit_field) VALUES
 ('{passed}','{actor}','{old_discovery}','glm-4.7-air','max_tokens'),
 ('{failed}','{actor}','{current_discovery}','deepseek-chat','max_tokens'),
 ('{pending}','{actor}','{current_discovery}','chat','max_tokens');
INSERT INTO gateway_onboarding_probe_results(probe_id,protocol_success,usage_status,consumption,error_code,latency_ms) VALUES
 ('{passed}',true,'confirmed_final','confirmed','',24),
 ('{failed}',true,'missing','unknown','gateway_onboarding_usage_unconfirmed',18);
COMMIT;""")
    return {**impact, "channel": channel, "name": channel_name, "current": current_version, "old": old_version,
            "passed": passed, "failed": failed, "pending": pending}


class CDP:
    def __init__(self, url: str):
        parsed = urllib.parse.urlsplit(url)
        self.socket = socket.create_connection((parsed.hostname, parsed.port), timeout=60)
        self.socket.settimeout(60)
        key = base64.b64encode(os.urandom(16)).decode()
        path = parsed.path + (("?" + parsed.query) if parsed.query else "")
        request = f"GET {path} HTTP/1.1\r\nHost: {parsed.hostname}:{parsed.port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nOrigin: http://{parsed.hostname}:{parsed.port}\r\n\r\n"
        self.socket.sendall(request.encode())
        response = self._read_until(b"\r\n\r\n")
        if not response.startswith(b"HTTP/1.1 101"):
            raise RuntimeError("Chrome DevTools WebSocket upgrade failed")
        self.next_id = 0
        self.network_requests: list[tuple[str, str]] | None = None

    def _read_until(self, suffix: bytes) -> bytes:
        data = b""
        while not data.endswith(suffix):
            chunk = self.socket.recv(4096)
            if not chunk:
                raise RuntimeError("Chrome DevTools connection closed")
            data += chunk
        return data

    def _read_exact(self, size: int) -> bytes:
        data = b""
        while len(data) < size:
            chunk = self.socket.recv(size - len(data))
            if not chunk:
                raise RuntimeError("Chrome DevTools frame ended early")
            data += chunk
        return data

    def _send_frame(self, payload: bytes, opcode: int = 1) -> None:
        mask = os.urandom(4)
        size = len(payload)
        header = bytes([0x80 | opcode])
        if size < 126:
            header += bytes([0x80 | size])
        elif size < 65536:
            header += bytes([0x80 | 126]) + struct.pack("!H", size)
        else:
            header += bytes([0x80 | 127]) + struct.pack("!Q", size)
        masked = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
        self.socket.sendall(header + mask + masked)

    def _receive_frame(self) -> tuple[int, bytes]:
        fragments = []
        opcode = 0
        while True:
            first, second = self._read_exact(2)
            final, current = first & 0x80, first & 0x0F
            masked, size = second & 0x80, second & 0x7F
            if size == 126:
                size = struct.unpack("!H", self._read_exact(2))[0]
            elif size == 127:
                size = struct.unpack("!Q", self._read_exact(8))[0]
            mask = self._read_exact(4) if masked else b""
            payload = self._read_exact(size)
            if masked:
                payload = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
            if current == 9:
                self._send_frame(payload, 10)
                continue
            if current == 8:
                raise RuntimeError("Chrome DevTools closed the page connection")
            if current:
                opcode = current
            fragments.append(payload)
            if final:
                return opcode, b"".join(fragments)

    def call(self, method: str, params: dict | None = None) -> dict:
        self.next_id += 1
        request_id = self.next_id
        self._send_frame(json.dumps({"id": request_id, "method": method, "params": params or {}}, separators=(",", ":")).encode())
        while True:
            opcode, payload = self._receive_frame()
            if opcode != 1:
                continue
            message = json.loads(payload)
            if message.get("id") != request_id:
                if self.network_requests is not None and message.get("method") == "Network.requestWillBeSent":
                    request = message["params"]["request"]
                    self.network_requests.append((request["method"], request["url"]))
                elif self.network_requests is not None and message.get("method") == "Network.webSocketCreated":
                    self.network_requests.append(("WS", message["params"]["url"]))
                continue
            if "error" in message:
                raise RuntimeError(f"CDP {method} failed with code {message['error'].get('code')}")
            return message.get("result", {})

    def close(self):
        self.socket.close()


def totp_code(secret: str) -> str:
    normalized = secret.strip().replace(" ", "").upper()
    normalized += "=" * ((8 - len(normalized) % 8) % 8)
    key = base64.b32decode(normalized)
    counter = int(time.time()) // 30
    digest = hmac.new(key, struct.pack("!Q", counter), hashlib.sha1).digest()
    offset = digest[-1] & 0x0F
    value = (struct.unpack("!I", digest[offset:offset + 4])[0] & 0x7FFFFFFF) % 1_000_000
    return f"{value:06d}"


def settlement_for_request(request_id: str) -> str:
    if not re.fullmatch(r"[0-9a-f-]{36}", request_id):
        raise RuntimeError("invalid Playground request identity")
    schema = os.environ.get("PHASE1_DATABASE_SCHEMA", "")
    dsn = os.environ.get("TEST_DATABASE_URL", "")
    if dsn != "postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable":
        raise RuntimeError("browser settlement lookup requires the dedicated 55439 database")
    qualified = "settlements"
    if schema:
        if not re.fullmatch(r"phase1qa_[0-9]+_[0-9]+", schema):
            raise RuntimeError("invalid isolated browser schema")
        qualified = f'"{schema}".settlements'
    result = subprocess.run(["psql", dsn, "-At", "-v", "ON_ERROR_STOP=1", "-c", f"SELECT id::text FROM {qualified} WHERE request_id='{request_id}'"], text=True, capture_output=True, check=True)
    settlement = result.stdout.strip()
    if not settlement:
        raise RuntimeError("Playground settlement was not persisted")
    return settlement


def validate_k3_detail(rows: list[list[str]], expected: dict[str, str]) -> None:
    fields = {}
    for term, value in zip(rows[::2], rows[1::2]):
        if term[0] != "DT" or value[0] != "DD" or term[1] in fields:
            raise RuntimeError("K3 request detail has a missing or duplicated field label")
        fields[term[1]] = value[1]
    if len(rows) % 2 or any(fields.get(k) != v for k, v in expected.items()):
        raise RuntimeError("K3 request detail field values do not match the request")


def validate_k3_stream(wire: str) -> dict:
    frames = wire.replace("\r\n", "\n").strip().split("\n\n")
    if len(frames) < 4 or frames[-1] != "data: [DONE]" or frames.count("data: [DONE]") != 1:
        raise RuntimeError("K3 stream did not end with a single DONE")
    chunks = []
    for frame in frames[:-1]:
        if not frame.startswith("data: "):
            raise RuntimeError("invalid K3 stream frame")
        chunk = json.loads(frame[6:])
        if chunk.get("model") != K3_MODEL_NAME or "error" in chunk:
            raise RuntimeError("K3 stream lost its public product identity")
        chunks.append(chunk)
    usage = chunks[-1].get("usage")
    if not isinstance(usage, dict) or chunks[-1].get("choices") != [] or any(
            c.get("usage") is not None for c in chunks[:-1]):
        raise RuntimeError("K3 stream requires exactly one final usage chunk")
    choices = [c["choices"][0] for c in chunks[:-1] if len(c.get("choices", [])) == 1]
    if (len(choices) != len(chunks) - 1 or choices[-1].get("finish_reason") != "stop" or
            any(c.get("finish_reason") for c in choices[:-1]) or
            not any(c.get("delta", {}).get("content") for c in choices)):
        raise RuntimeError("K3 content or stop event missing or misplaced")
    counts = [usage.get(key) for key in ("prompt_tokens", "completion_tokens", "total_tokens")]
    if any(type(v) is not int or v <= 0 for v in counts) or counts[0] + counts[1] != counts[2]:
        raise RuntimeError("K3 final usage is inconsistent")
    return {"chunks": len(chunks), "input_tokens": counts[0], "output_tokens": counts[1]}


def validate_k3_route_history(observation: dict, offer_revision: int, *, observer: bool = False) -> None:
    rows = observation["rows"]
    # None means the action was absent. Observers must not get a write control,
    # even a disabled one. Administrators must see why both actions are locked.
    disabled = None if observer else True
    if (any(observation[field] is not True for field in ("catalog_notice", "notice", "older_visible", "fits")) or
            observation["edit_disabled"] is not disabled or
            sorted(row["revision"] for row in rows) != [1, offer_revision] or
            [row["revision"] for row in rows if row["active"]] != [offer_revision] or
            any(row["disabled"] is not disabled for row in rows)):
        raise RuntimeError(f"K3 history visibility or role guard failed (observer={observer}): {observation}")


def validate_supply_execution(observation: dict, *, observer: bool, viewport: str) -> None:
    """Validate the read-only supply/execution workbench contract from DOM facts."""
    required = ("channel_selected", "detail_loaded", "old_version_visible", "request_link",
                "version_link", "history_link", "refresh_get_only", "forbidden_writes", "width")
    if any(key not in observation for key in required):
        raise RuntimeError(f"supply/execution observation is incomplete: {observation}")
    if not all(observation[key] is True for key in required[:-1]):
        raise RuntimeError(f"supply/execution read contract failed ({viewport}, observer={observer}): {observation}")
    width = observation["width"]
    if not isinstance(width, dict) or width.get("viewport") != (390 if viewport == "mobile390" else 1440):
        raise RuntimeError(f"supply/execution viewport mismatch: {observation}")
    if max(width.get("document", 0), width.get("body", 0)) > width["viewport"]:
        raise RuntimeError(f"supply/execution horizontal overflow: {observation}")


def validate_profit_cards(report: dict, cards: list[list[str]]) -> None:
    def fiat(value: str | None) -> str:
        if value is None:
            return "待核对"
        units, micro = divmod(abs(int(value)), 1_000_000)
        sign = "−" if int(value) < 0 else ""
        symbol = {"CNY": "¥", "USD": "$"}[report["gross_margin_currency"]]
        return f"{sign}{symbol}{units:,}.{micro:06d}"

    if ((report["unknown_provider_costs"] or report["unsettled_requests"]) and
            any(report[key] is not None for key in ("provisional_gross_margin", "bill_confirmed_gross_margin"))):
        raise RuntimeError("incomplete costs or settlement acquired a margin")
    expected = [["暂估贡献毛利", fiat(report["provisional_gross_margin"])],
                ["账单确认贡献毛利", fiat(report["bill_confirmed_gross_margin"])]]
    if cards != expected:
        raise RuntimeError("workbench margins did not match the exact report row")


def validate_offer_routing(observation: dict, offer_revision: int, *, observer: bool) -> None:
    if (any(observation.get(key) is not True for key in ("managed", "disclosed", "policy", "priced", "fits")) or
            observation.get("revision") != offer_revision or observation.get("edit") is not False or
            observation.get("publication") is not (not observer) or observation.get("evidence") != 2 or
            observation.get("candidates") != sorted([K3_PRIMARY_MODEL, K3_SECONDARY_MODEL]) or
            observer and observation.get("verdict") != "matched"):
        raise RuntimeError(f"offer workbench lost original contract or read-only role: {observation}")


class Browser:
    def __init__(self, base_url: str, output: pathlib.Path):
        self.base_url = base_url.rstrip("/")
        self.output = output
        self.profile = pathlib.Path(tempfile.mkdtemp(prefix="moni-phase1-chrome-"))
        self.process = subprocess.Popen([CHROME, "--headless=new", "--disable-gpu", "--no-proxy-server", "--no-first-run", "--no-default-browser-check", "--remote-allow-origins=*", "--remote-debugging-port=0", f"--user-data-dir={self.profile}", "about:blank"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        port_file = self.profile / "DevToolsActivePort"
        deadline = time.monotonic() + 20
        while not port_file.exists() and time.monotonic() < deadline:
            if self.process.poll() is not None:
                raise RuntimeError("isolated Chrome exited before DevTools was ready")
            time.sleep(0.05)
        if not port_file.exists():
            raise RuntimeError("isolated Chrome DevTools port was not created")
        port = int(port_file.read_text().splitlines()[0])
        pages = json.load(urllib.request.urlopen(f"http://127.0.0.1:{port}/json/list", timeout=5))
        page = next(item for item in pages if item.get("type") == "page")
        self.cdp = CDP(page["webSocketDebuggerUrl"])
        self.cdp.call("Page.enable")
        self.cdp.call("Runtime.enable")
        self.last_login = 0.0
        self.totp_last_step = -1

    def fresh_totp(self, secret: str) -> str:
        step = int(time.time()) // 30
        if step <= self.totp_last_step:
            wait = (self.totp_last_step + 1) * 30 - time.time() + 0.05
            if wait > 0:
                time.sleep(wait)
        code = totp_code(secret)
        self.totp_last_step = int(time.time()) // 30
        return code

    def pace_login(self):
        remaining = 12.05 - (time.monotonic() - self.last_login)
        if remaining > 0:
            time.sleep(remaining)
        self.last_login = time.monotonic()

    def evaluate(self, expression: str):
        result = self.cdp.call("Runtime.evaluate", {"expression": expression, "returnByValue": True, "awaitPromise": True})
        if "exceptionDetails" in result:
            raise RuntimeError("page evaluation failed")
        return result.get("result", {}).get("value")

    def api(self, path: str, method: str = "GET", body: dict | None = None, idempotency_key: str = ""):
        expression = f"""(()=>{{const path={json.dumps(path)},method={json.dumps(method)},body={json.dumps(body)},key={json.dumps(idempotency_key)};return (async()=>{{let headers={{'Accept':'application/json'}};if(key)headers['Idempotency-Key']=key;if(body!==null){{const me=await fetch('/api/me',{{credentials:'include'}}).then(r=>r.json());headers['Content-Type']='application/json';headers['X-CSRF-Token']=me.data.csrf_token;}}const response=await fetch(path,{{method,headers,credentials:'include',body:body===null?undefined:JSON.stringify(body)}});const payload=await response.json();return{{status:response.status,payload}};}})();}})()"""
        result = self.evaluate(expression)
        if not result or not 200 <= result["status"] < 300:
            raise RuntimeError(f"browser API {method} {path} failed: {result}")
        return result["payload"]

    def wait(self, expression: str, timeout: float = 20):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if self.evaluate(expression):
                return
            time.sleep(0.1)
        raise RuntimeError("required browser state did not arrive")

    def viewport(self, width: int, height: int):
        self.cdp.call("Emulation.setDeviceMetricsOverride", {"width": width, "height": height, "deviceScaleFactor": 1, "mobile": width == 390})

    def navigate(self, path: str, expected: str | None = None):
        url = path if path.startswith("http") else self.base_url + path
        self.cdp.call("Page.navigate", {"url": url})
        self.wait("document.readyState === 'complete' && document.body && document.body.innerText.length > 0")
        if expected:
            self.wait(f"document.body.innerText.includes({json.dumps(expected)})")
        self.wait("!document.querySelector('.el-loading-mask')")

    def fill(self, selector: str, value: str):
        if not self.evaluate(f"(()=>{{const e=document.querySelector({json.dumps(selector)});if(!e)return false;e.focus();e.select();return true}})()"):
            raise RuntimeError(f"input not found: {selector}")
        self.cdp.call("Input.insertText", {"text": value})

    def click_text(self, text: str, selector: str = "button"):
        expression = f"(()=>{{const e=[...document.querySelectorAll({json.dumps(selector)})].find(x=>x.innerText.trim().includes({json.dumps(text)})&&!x.disabled&&x.getClientRects().length);if(!e)return false;e.click();return true}})()"
        if not self.evaluate(expression):
            raise RuntimeError(f"click target not found: {text}")

    def click_visible(self, selector: str):
        point = self.evaluate(f"(()=>{{const e=document.querySelector({json.dumps(selector)});if(!e)return null;e.scrollIntoView({{block:'center',inline:'center'}});const r=e.getBoundingClientRect();const hit=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);return{{x:r.left+r.width/2,y:r.top+r.height/2,left:r.left,right:r.right,top:r.top,bottom:r.bottom,viewport:innerWidth,height:innerHeight,hit:hit===e||e.contains(hit)}}}})()")
        # A click lands on the element centre, not its full rectangle. Element
        # Plus poppers may overhang the viewport edge by a few pixels while the
        # centre remains visible and hit-testable, so require the centre inside
        # the viewport and a positive hit at that exact point.
        if not point or not point['hit'] or not 0 <= point['x'] < point['viewport'] or not 0 <= point['y'] < point['height']:
            raise RuntimeError(f"visible click target is outside the viewport or covered: {selector} {point}")
        for event in ('mousePressed', 'mouseReleased'):
            self.cdp.call('Input.dispatchMouseEvent', {'type': event, 'x': point['x'], 'y': point['y'], 'button': 'left', 'clickCount': 1})

    def fill_login_form(self, email: str, password: str):
        # The login form re-renders when the async capability probe resolves,
        # which can detach a just-focused input and swallow CDP-inserted text.
        # Read the values back and refill before submitting.
        for attempt in range(3):
            self.fill('input[type="email"]', email)
            self.fill('input[type="password"]', password)
            try:
                ok = self.evaluate(f"(()=>{{const e=document.querySelector('input[type=\"email\"]'),p=document.querySelector('input[type=\"password\"]');return !!e&&!!p&&e.value==={json.dumps(email)}&&p.value.length==={len(password)}}})()")
            except RuntimeError:
                ok = False
            if ok:
                return
            time.sleep(1)
        raise RuntimeError("login form did not retain typed credentials")

    def login(self, email: str, password: str):
        self.pace_login()
        self.navigate("/login")
        self.fill_login_form(email, password)
        self.click_text("登录工作空间")
        self.wait("!!document.querySelector('.app-shell')")

    def logout(self):
        self.evaluate("document.querySelector('.user-button')?.click()")
        self.wait("document.body.innerText.includes('退出登录')")
        self.click_text("退出登录", ".el-dropdown-menu__item")
        self.wait("location.pathname === '/login'")

    def reauth(self, password: str, totp_secret: str = ""):
        self.evaluate("document.querySelector('.user-button')?.click()")
        self.wait("document.body.innerText.includes('敏感操作再认证')")
        self.click_text("敏感操作再认证", ".el-dropdown-menu__item")
        self.wait("!!document.querySelector('.el-dialog input[type=password]')")
        self.fill(".el-dialog input[type=password]", password)
        if self.evaluate("!!document.querySelector('.el-dialog input[autocomplete=one-time-code]')"):
            if not totp_secret:
                raise RuntimeError("MFA reauthentication requires the in-memory secret")
            self.fill(".el-dialog input[autocomplete=one-time-code]", self.fresh_totp(totp_secret))
        self.click_text("验证身份", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog input[type=password]')")

    def fill_form_item(self, label: str, value: str):
        expression = f"(()=>{{const items=[...document.querySelectorAll('.el-form-item')];const item=items.find(x=>x.innerText.includes({json.dumps(label)}));const e=item&&item.querySelector('input,textarea');if(!e)return false;e.focus();e.select();return true}})()"
        if not self.evaluate(expression):
            raise RuntimeError(f"form field not found: {label}")
        self.cdp.call("Input.insertText", {"text": value})

    def text_value(self, selector: str) -> str:
        return self.evaluate(f"(()=>{{const e=document.querySelector({json.dumps(selector)});return e?('value' in e?e.value:e.textContent):''}})()") or ""

    def select_form_item(self, label: str, option: str):
        expression = f"(()=>{{const item=[...document.querySelectorAll('.el-form-item')].find(x=>x.innerText.includes({json.dumps(label)}));const e=item&&(item.querySelector('.el-select__wrapper')||item.querySelector('.el-select'));if(!e)return false;e.click();return true}})()"
        if not self.evaluate(expression):
            raise RuntimeError(f"select field not found: {label}")
        self.wait("!!document.querySelector('.el-select-dropdown__item')")
        option_expression = f"(()=>{{const e=[...document.querySelectorAll('.el-select-dropdown__item')].find(x=>x.innerText.trim().includes({json.dumps(option)})&&x.getClientRects().length);if(!e)return false;e.click();return true}})()"
        if not self.evaluate(option_expression):
            raise RuntimeError(f"select option not found: {option}")

    def click_row_action(self, row_text: str, action: str):
        expression = f"(()=>{{const row=[...document.querySelectorAll('.el-table__row')].find(x=>x.innerText.includes({json.dumps(row_text)})&&x.getClientRects().length);const e=row&&[...row.querySelectorAll('button')].find(x=>x.innerText.includes({json.dumps(action)})&&!x.disabled&&x.getClientRects().length);if(!e)return false;e.click();return true}})()"
        self.wait(expression)

    def enable_mfa(self) -> str:
        self.navigate("/security", "账号安全")
        self.click_text("开始设置 MFA")
        self.wait("!!document.querySelector('.manual-enrollment .secret-display')")
        secret = self.text_value(".manual-enrollment .secret-display").strip()
        if not secret:
            raise RuntimeError("MFA enrollment secret was not generated")
        self.click_text("我已安全保存恢复码", ".el-checkbox")
        self.fill('input[autocomplete="one-time-code"]', self.fresh_totp(secret))
        self.click_text("验证并启用")
        self.wait("!document.querySelector('.manual-enrollment')")
        self.navigate("/security", "已启用")
        return secret

    def login_mfa(self, email: str, password: str, secret: str):
        self.pace_login()
        self.navigate("/login")
        self.fill_login_form(email, password)
        self.click_text("登录工作空间")
        self.wait("!!document.querySelector('input[autocomplete=one-time-code]')")
        self.fill('input[autocomplete="one-time-code"]', self.fresh_totp(secret))
        self.click_text("验证并继续")
        self.wait("!!document.querySelector('.app-shell')")

    def change_password(self, current: str, new: str, secret: str):
        self.navigate("/security", "修改登录密码")
        fields = self.evaluate("[...document.querySelectorAll('input[type=password]')].map((e,i)=>({i,autocomplete:e.autocomplete}))")
        if len(fields) < 3:
            raise RuntimeError("password change fields are incomplete")
        self.fill('input[autocomplete="current-password"]', current)
        self.fill('input[autocomplete="new-password"]', new)
        self.evaluate("document.querySelectorAll('input[autocomplete=new-password]')[1].focus()")
        self.cdp.call("Input.insertText", {"text": new})
        self.fill('input[autocomplete="one-time-code"]', self.fresh_totp(secret))
        self.click_text("更改密码并重新登录")
        self.wait("location.pathname === '/login' || !!document.querySelector('.el-alert--error')")
        if self.evaluate("location.pathname !== '/login'"):
            detail = self.evaluate("(()=>({path:location.pathname,error:document.querySelector('.el-alert--error')?.textContent||'',code_inputs:[...document.querySelectorAll('input[autocomplete=one-time-code]')].map(e=>({filled:e.value.length>0,disabled:e.disabled,display:getComputedStyle(e).display}))}))()")
            raise RuntimeError(f"password change rejected: {detail}")
        self.wait("location.pathname === '/login'")

    def check_chat_tool_response(self, viewport: str) -> dict:
        self.wait("document.body.innerText.includes('响应接收完成') && document.body.innerText.includes('tool_calls')", 45)
        observation = self.evaluate("(()=>({text:document.body.innerText,calls:[...document.querySelectorAll('.playground-tool')].map(e=>({index:e.getAttribute('data-tool-index'),text:e.innerText})),requestId:document.querySelector('.playground-request code')?.textContent||'',scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth,viewport:innerWidth}))()")
        required = ["模型终态：tool_calls", "仅展示 · 未执行", "浏览器只确认响应接收完成，不代表已结算", "call_weather", "call_time", '{"city":"Paris"}', '{"zone":"UTC"}']
        if len(observation["calls"]) != 2 or [call["index"] for call in observation["calls"]] != ["0", "1"] or any(value not in observation["text"] for value in required):
            raise RuntimeError(f"Chat tool terminal DOM is incomplete: {observation}")
        if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
            raise RuntimeError(f"Chat tool response has horizontal overflow: {observation}")
        if not re.fullmatch(r"[0-9a-f-]{36}", observation["requestId"]):
            raise RuntimeError("Chat tool request identity is missing")
        folder = self.output / "P1-UI-01"
        folder.mkdir(parents=True, exist_ok=True)
        screenshot = folder / f"chat-tools-{viewport}.png"
        self.screenshot(screenshot)
        return {"name": f"Chat SSE 双工具按 index 重组、tool_calls 终态、未执行与结算边界（{viewport}）", "request_id": observation["requestId"], "settlement_id": settlement_for_request(observation["requestId"]), "calls": observation["calls"], "viewport": viewport, "screenshot": str(screenshot.relative_to(self.output))}

    def check_k3_pricing_disclosure(self, viewport: str) -> dict:
        self.navigate("/pricing")
        self.wait("document.body.innerText.includes('k3-dynamic') && document.body.innerText.includes('并非固定')")
        observation = self.evaluate("(()=>({text:document.body.innerText,scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth,viewport:innerWidth}))()")
        required = ["并非固定 K3", "适用场景：编码（非推理）", "当 任务是「编码（非推理）」", "DeepSeek Chat", "首选候选熔断或不可用", "GLM 4.7 Air", "公开质量下限", "≥ 0.80 answer_score", "无降档", "缓存关闭", "reasoning 参数拒绝", "固定全额结算"]
        missing = [value for value in required if value not in observation["text"]]
        if missing:
            raise RuntimeError(f"k3 dynamic disclosure is incomplete on the pricing page: missing={missing}")
        if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
            raise RuntimeError(f"k3 dynamic disclosure has horizontal overflow: {observation}")
        folder = self.output / "P1-CAT-01"
        folder.mkdir(parents=True, exist_ok=True)
        screenshot = folder / f"k3-disclosure-{viewport}.png"
        self.screenshot(screenshot)
        return {"name": f"k3-dynamic 商品页规则行披露：并非固定 K3、公开候选集、适用场景与质量下限（{viewport}）", "screenshot": str(screenshot.relative_to(self.output))}

    def k3_dynamic_echo_and_request_detail(self) -> dict:
        name = "phase1-browser-k3-" + uuid.uuid4().hex[:10]
        self.navigate("/keys", "API 密钥")
        self.click_text("创建密钥")
        self.fill('input[placeholder="例如：生产环境服务"]', name)
        self.click_text("允许全部已授权模型", ".el-checkbox")
        self.click_text("创建并显示密钥")
        self.wait("!!document.querySelector('.secret-display')")
        api_key = self.text_value(".secret-display").strip()
        if not api_key.startswith("mg_"):
            raise RuntimeError("k3 one-time API key was not displayed")
        self.click_text("已保存，关闭")
        self.wait("!document.querySelector('.secret-display')")
        # The key travels only through Input.insertText into the form field; the
        # echo fetch reads it back from the DOM so it never enters an expression
        # or the evidence JSON.
        self.navigate("/playground", "API 联调")
        self.fill('input[placeholder="粘贴当前租户的 API 密钥"]', api_key)
        echo = self.evaluate("(async()=>{const input=document.querySelector('input[placeholder=\"粘贴当前租户的 API 密钥\"]');if(!input)return {status:0};const response=await fetch('/v1/chat/completions',{method:'POST',headers:{'Content-Type':'application/json','Authorization':'Bearer '+input.value},body:JSON.stringify({model:'k3-dynamic',messages:[{role:'user',content:'k3 dynamic echo'}],max_tokens:8,stream:false})});const payload=await response.json();return {status:response.status,model:payload.model,finish:payload.choices&&payload.choices[0]?payload.choices[0].finish_reason:'',code:payload.error&&payload.error.code||'',request:response.headers.get('X-Request-ID')||''}})()")
        if not echo or echo.get("status") != 200 or echo.get("model") != "k3-dynamic" or echo.get("finish") != "stop" or not re.fullmatch(r"[0-9a-f-]{36}", echo.get("request", "")):
            raise RuntimeError(f"k3 dynamic response did not echo the product id: {echo}")
        settlement_id = settlement_for_request(echo["request"])
        reason = phase1_fixture_psql_value(f"SELECT reason FROM settlements WHERE id='{settlement_id}'")
        if reason != "charged_fixed_full_reservation":
            raise RuntimeError(f"k3 dynamic settlement mode mismatch: {reason}")
        stream = self.evaluate("""(async () => {
            const key = document.querySelector('input[placeholder="粘贴当前租户的 API 密钥"]').value;
            const response = await fetch('/v1/chat/completions', {
                method:'POST', headers:{'Content-Type':'application/json', Authorization:'Bearer '+key},
                body:JSON.stringify({model:'k3-dynamic', messages:[{role:'user',content:'k3 dynamic stream'}],
                    max_tokens:8, stream:true, stream_options:{include_usage:true}})
            });
            return {status:response.status, request:response.headers.get('X-Request-ID'),
                    type:response.headers.get('Content-Type'), wire:await response.text()};
        })()""")
        if stream["status"] != 200 or not (stream["type"] or "").startswith("text/event-stream"):
            raise RuntimeError("K3 streaming request failed")
        streamed = validate_k3_stream(stream["wire"])
        stream_id = stream["request"]
        stream_settlement = settlement_for_request(stream_id)
        if stream_id == echo["request"] or not re.fullmatch(r"[0-9a-f-]{36}", stream_settlement):
            raise RuntimeError("K3 stream requires its own request and unique settlement")
        if (streamed["input_tokens"], streamed["output_tokens"]) != (5, 8):
            raise RuntimeError("K3 stream does not match the fixed mock quantities")
        matched = phase1_fixture_psql_value(f"""
            SELECT count(*) FROM settlements s JOIN reservations r ON r.request_id = s.request_id
            JOIN request_records q ON q.id = s.request_id
            JOIN finalization_records f ON f.id = q.latest_finalization_id
            WHERE s.id = '{stream_settlement}' AND s.reason = 'charged_fixed_full_reservation'
              AND q.id = '{stream_id}' AND f.retail_usage_state = 'confirmed_final'
              AND meter_event_quantity(f.event_id,'text_input_token') = 5
              AND meter_event_quantity(f.event_id,'text_output_token') = 8
              AND s.charged_amount = r.amount AND r.amount = 108 AND r.status = 'settled'
              AND (SELECT count(*) FROM upstream_attempts WHERE request_id = s.request_id) = 1
        """)
        if matched != "1":
            raise RuntimeError("K3 stream must charge its full reservation for one upstream attempt")
        streamed.update(request_id=stream_id, settlement_id=stream_settlement)

        def check_detail(request_id: str, settlement: str, screenshot: pathlib.Path) -> str:
            physical = phase1_fixture_psql_value(f"""
                SELECT selected_physical_model_id FROM route_decisions WHERE request_id = '{request_id}'
            """)
            if not re.fullmatch(r"[0-9a-f-]{36}", physical):
                raise RuntimeError("K3 requires one selected physical model")
            self.navigate("/requests?request_id=" + urllib.parse.quote(request_id), "调用记录")
            self.wait(f"document.querySelector('.el-dialog .detail-list')?.innerText.includes('{settlement}')", 30)
            rows = self.evaluate("""[...document.querySelector('.el-dialog .detail-list').children]
                .map(e => [e.tagName, e.innerText.trim()])""")
            fields = {"请求 ID": request_id, "模型": K3_MODEL_NAME, "服务档位": "standard",
                      "物理模型 ID": physical, "生成结果": "成功", "收费状态": "已结算", "结算单 ID": settlement}
            if request_id == stream_id:
                fields["完整用量（输入 / 输出）"] = "5 / 8"
            validate_k3_detail(rows, fields)
            self.check_page_width("K3 request detail")
            self.screenshot(screenshot)
            return str(screenshot.relative_to(self.output))

        folder = self.output / "P1-UI-01"
        folder.mkdir(parents=True, exist_ok=True)
        checks = {}
        for viewport, width, height in VIEWPORTS:
            self.viewport(width, height)
            plain_detail = check_detail(echo["request"], settlement_id, folder / f"k3-request-detail-{viewport}.png")
            stream_detail = check_detail(stream_id, stream_settlement, folder / f"k3-stream-detail-{viewport}.png")
            checks[viewport] = {"stream": {**streamed, "screenshot": stream_detail}, "name": f"k3-dynamic 非流式与流式逐块回显商品 ID、请求详情显示实际服务物理模型与服务档位（{viewport}）", "request_id": echo["request"], "settlement_id": settlement_id, "screenshot": plain_detail}
        self.navigate("/keys", "API 密钥")
        self.click_row_action(name, "撤销")
        self.click_text("确认撤销", ".el-message-box button")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(name)})&&x.innerText.includes('已撤销'))")
        return {"echo": {"model": echo["model"], "finish": echo["finish"]}, "settlement_id": settlement_id, "settlement_reason": reason, "checks": checks}

    def request_lookup_failure(self, api_key: str, model: str) -> str:
        # Use the isolated deterministic mock; keep the credential and stream
        # body out of the browser evidence. An interrupted stream is not retried.
        payload = {
            "model": model, "stream": True, "max_tokens": 16,
            "messages": [{"role": "user", "content": "查单验收 [[mock:fault=drop_after_events:2]]"}],
        }
        observation = self.evaluate(f"""(async()=>{{
          const response=await fetch('/v1/chat/completions',{{method:'POST',credentials:'omit',headers:{{'Content-Type':'application/json','Authorization':'Bearer '+{json.dumps(api_key)}}},body:JSON.stringify({json.dumps(payload)})}});
          const stream=await response.text();
          return {{status:response.status,requestID:response.headers.get('X-Request-ID'),done:stream.includes('data: [DONE]'),failed:stream.includes('stream_failed')}};
        }})()""")
        if not observation or observation["status"] != 200 or observation["done"] or not observation["failed"] or not observation["requestID"]:
            raise RuntimeError(f"interrupted request did not expose its expected stream failure: {observation}")
        return observation["requestID"]

    def check_platform_request_lookup(self, direct_id: str, direct_settlement: str, failed_id: str) -> dict:
        self.navigate("/platform/reports", "按请求 ID 查单")
        panel = 'section[aria-label="按请求 ID 查单"]'
        result = REQUEST_LOOKUP_RESULT
        summaries = []
        for request_id, kind in ((direct_id, "direct_success"), (failed_id, "interrupted_missing_usage")):
            if kind == "interrupted_missing_usage":
                self.fill(f'{panel} input[aria-label="完整请求 ID"]', str(uuid.uuid4()))
                self.click_text("查单", f"{panel} button")
                self.wait(f"!!document.querySelector({json.dumps(panel + ' .lookup-error')}) && !document.querySelector({json.dumps(result)})")
            self.fill(f'{panel} input[aria-label="完整请求 ID"]', request_id)
            self.click_text("查单", f"{panel} button")
            self.wait(f"document.querySelector({json.dumps(result)})?.innerText.includes({json.dumps(request_id)}) || !!document.querySelector({json.dumps(panel + ' .lookup-error')})")
            projection = self.api(f"/api/platform/requests/{request_id}")["data"]
            attempts = projection["attempts"]
            if kind == "direct_success":
                final_attempt = attempts[-1] if attempts else {}
                states = projection["status"], projection["billing_status"], projection["protocol_outcome"]
                if (states != ("succeeded", "settled", "completed")
                        or (projection["settlement"] or {}).get("id") != direct_settlement
                        or projection["reconciliation"] is not None
                        or final_attempt.get("channel_kind") != "direct"
                        or (final_attempt.get("usage") or {}).get("status") != "confirmed_final"):
                    raise RuntimeError("direct request lookup did not retain its confirmed attempt, original settlement and no reconciliation")
                if self.evaluate(f"!!document.querySelector({json.dumps(REQUEST_RECONCILIATION_LINK)})"):
                    raise RuntimeError("settled direct request displayed a reconciliation link")
                expected = ["已结算", "最终量已确认", "直连供应商", direct_settlement]
            else:
                states = projection["status"], projection["billing_status"], projection["protocol_outcome"]
                if (states != ("failed", "pending_reconciliation", "failed")
                        or projection["settlement"] is not None
                        or len(attempts) != 1
                        or (attempts[0]["usage"] or {}).get("status") != "missing"
                        or attempts[0]["cost"]["amount"] is not None):
                    raise RuntimeError("interrupted request lookup acquired a settlement, known cost, or another dispatch")
                expected = ["待核对", "用量缺失"]
            expected.extend(attempt["id"] for attempt in attempts)
            expected.extend(attempt["channel_version_id"] for attempt in attempts if attempt["channel_version_id"])
            visible = self.evaluate(f"""(()=>{{
              const root=document.querySelector({json.dumps(result)});
              const text=root?.innerText??'';
              return {{matched:{json.dumps([request_id, *expected])}.every(value=>text.includes(value)),width:document.documentElement.scrollWidth,viewport:innerWidth}};
            }})()""")
            if not visible["matched"] or visible["width"] > visible["viewport"]:
                raise RuntimeError(f"request lookup UI mismatch for {kind}: {visible}")
            profit = self.check_request_profit(projection, kind)
            summaries.append({"kind": kind, "request_id": request_id, "billing_status": projection["billing_status"],
                              "attempt_count": len(attempts), "profit": profit})
        return {"name": "请求 ID 查单区分直连结算与断流缺量，核对贡献毛利并下钻执行观察，找不到时清除旧明细", "scenarios": summaries}

    def check_request_profit(self, lookup: dict, kind: str) -> dict:
        request_id = lookup["request_id"]
        target = {key: lookup[key] for key in ("request_id", "tenant_id", "source")}
        self.click_visible('[data-testid="lookup-open-profit"]')
        self.check_browser_path("/platform/request-profit", target)
        summary = '[data-testid="request-profit-summary"]'
        self.wait(f"!!document.querySelector({json.dumps(summary)})")
        query = urllib.parse.urlencode({"tenant_id": lookup["tenant_id"], "source": lookup["source"]})
        data = self.api(f"/api/platform/requests/{request_id}/profit?{query}")["data"]
        report = data["report"]
        attempts = [row["id"] for row in lookup["attempts"]]
        if (data["lookup"] != lookup or report["request_id"] != request_id or report["tenant_id"] != lookup["tenant_id"] or
                report["attempt_count"] != len(attempts) or report["request_count"] != 1 or
                {(row["attempt_id"], row["phase"]) for row in data["observations"]} !=
                {(attempt, phase) for attempt in attempts for phase in ("execution", "finalization")}):
            raise RuntimeError("profit drill-down mixed requests, lost observations, or replayed upstream work")
        if kind == "interrupted_missing_usage" and (report["unsettled_requests"] != 1 or report["unknown_provider_costs"] < 1):
            raise RuntimeError("interrupted request did not retain its unsettled or unknown cost status")
        if kind == "direct_success" and report["unsettled_requests"] != 0:
            raise RuntimeError("settled request lost its settlement in the workbench")
        cards = self.evaluate("""[...document.querySelectorAll('[data-testid="request-profit-summary"] .profit-values > div')]
              .slice(2).map(card => [card.querySelector('span').innerText, card.querySelector('strong').innerText])""")
        validate_profit_cards(report, cards)
        self.check_page_width("request profit")
        self.evaluate(f"document.querySelector({json.dumps(summary)}).scrollIntoView({{block:'center'}})")
        self.wait(f"document.querySelector({json.dumps(REQUEST_LOOKUP_RESULT)}).getAnimations({{subtree:true}}).every(a=>a.playState!=='running')")
        screenshot = self.output / "P1-RP-01" / f"profit-{self.evaluate('innerWidth')}-{kind}.png"
        screenshot.parent.mkdir(parents=True, exist_ok=True)
        self.screenshot(screenshot)
        self.click_visible('[data-testid="profit-open-attempts"]')
        self.wait(f"""(()=>{{
          const facts = [...document.querySelectorAll('[data-testid="profit-observations"]')];
          return document.activeElement?.matches('[data-testid="lookup-attempts-heading"]') &&
            facts.length === {len(attempts)} && facts.every((row, i) =>
              row.innerText.includes('执行 ·') && row.innerText.includes('收尾 ·') &&
              row.closest('article').innerText.includes({json.dumps(attempts)}[i]));
        }})()""")
        self.click_visible('[data-testid="profit-back-reports"]')
        self.check_browser_path("/platform/reports", target)
        self.wait(f"document.querySelector({json.dumps(REQUEST_LOOKUP_RESULT)})?.innerText.includes({json.dumps(request_id)})")
        return {"observations": len(data["observations"]), "unknown_costs": report["unknown_provider_costs"],
                "unsettled": report["unsettled_requests"], "evidence": str(screenshot.relative_to(self.output))}

    def check_browser_path(self, path: str, query: dict[str, str]):
        self.wait(f"""(()=>{{
          const params = new URLSearchParams(location.search), expected = {json.dumps(query)};
          return location.pathname === {json.dumps(path)} &&
            [...params].length === Object.keys(expected).length &&
            Object.entries(expected).every(([key, value]) => params.get(key) === value);
        }})()""")

    def check_supply_execution(self, fixture: dict, *, gateway: dict | None = None, observer: bool = False) -> dict:
        channel, version = fixture["channel_id"], fixture["version_id"]
        target = {key: fixture[key] for key in ("request_id", "tenant_id")}
        target["source"] = "text"
        selected = f'{SUPPLY_DETAIL}[data-channel-id="{channel}"]'
        old = f'[data-testid="supply-execution-version-link"][data-version="{version}"]'
        request = f'a[data-testid="supply-execution-request-link"][href*="request_id={target["request_id"]}"]'
        ready = f"""!!document.querySelector('{SUPPLY_WORKBENCH}[aria-busy="false"]') &&
                       !document.querySelector('.el-loading-mask,.el-alert--error')"""
        self.navigate("/platform/supply-execution", "供应与执行")
        self.wait(f"!!document.querySelector('{SUPPLY_DETAIL}') && {ready}")

        def click_control(selector: str, *, scroll: bool = True):
            # A teleported popper must stay fixed while clicking its filtered option.
            # Hit-test a rendered fragment, since wrapped request IDs have line gaps.
            point = self.evaluate(f"""(async () => {{
              const el = document.querySelector({json.dumps(selector)});
              if (!el) return null;
              if ({json.dumps(scroll)}) el.scrollIntoView({{block:'center',inline:'center'}});
              await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
              const r = el.getClientRects()[0];
              if (!r || !r.width || !r.height) return null;
              const x = r.x+r.width/2, y = r.y+r.height/2;
              return el.contains(document.elementFromPoint(x,y)) ? {{x,y}} : null;
            }})()""")
            if not point:
                raise RuntimeError(f"supply control outside viewport or covered: {selector}")
            for event in ("mousePressed", "mouseReleased"):
                self.cdp.call("Input.dispatchMouseEvent", {"type": event, **point, "button": "left", "clickCount": 1})

        def select_channel(key: str, name: str):
            click_control(SUPPLY_CHANNEL_SELECT)
            self.fill(f"{SUPPLY_CHANNEL_SELECT} input", name)
            option = f'.el-select-dropdown__item[data-value="{key}"]'
            self.wait(f"""(() => {{
              const el = document.querySelector('{option}');
              if (!el || !el.getBoundingClientRect().height) return false;
              const visible = [...el.closest('ul').querySelectorAll('.el-select-dropdown__item')]
                .filter(o => o.getClientRects().length);
              if (visible.length !== 1 || visible[0] !== el) return false;
              const r = el.getBoundingClientRect();
              return el.contains(document.elementFromPoint(r.x+r.width/2, r.y+r.height/2)) &&
                !el.closest('.el-popper')?.getAnimations({{subtree:true}}).some(a=>a.playState==='running');
            }})()""")
            click_control(option, scroll=False)
            self.wait(f"""!!document.querySelector('{SUPPLY_DETAIL}[data-channel-id="{key}"]') &&
                             !document.querySelector('{SUPPLY_CHANNEL_SELECT} [aria-expanded=true]') &&
                             !document.querySelector('{option}').getClientRects().length && {ready}""")

        if gateway:
            select_channel(gateway["channel"], gateway["name"])
            click_control('[data-testid="supply-execution-history-link"]')
            wait_gateway_probe_history(self, gateway["current"], [
                ("待核对", [gateway["pending"], "chat", "用量待确认"]),
                ("未通过", [gateway["failed"], "deepseek-chat", "用量缺失"]),
            ])
            close_gateway_probe_history(self)
            self.wait("![...document.querySelectorAll('.el-overlay')].some(e => e.getClientRects().length)")
            check_gateway_dom(self)
        select_channel(channel, fixture["channel_name"])
        self.wait(f"!!document.querySelector('{old}') && !!document.querySelector('{request}')")
        self.check_page_width("supply and execution workbench")
        check_gateway_dom(self)
        network = []
        self.cdp.network_requests = network
        self.cdp.call("Network.enable")
        try:
            click_control(SUPPLY_REFRESH)
            self.wait(f"!!document.querySelector('{selected}') && !!document.querySelector('{old}') && {ready}")
        finally:
            self.cdp.call("Network.disable")
            self.cdp.network_requests = None
        base = self.base_url + "/api/platform/supply-execution/channels"
        gets = [url.split("?", 1)[0] for method, url in network if method == "GET"]
        facts = self.evaluate(f"""(() => {{
          const root=document.querySelector('{SUPPLY_WORKBENCH}');
          const old=root.querySelector('{old}'), link=root.querySelector('{request}');
          const writes=[...root.querySelectorAll('button,a')].some(el=>
            /发起试调|开始探测|发现模型|刷新下游|回放|写入|编辑|派发|核对/.test(el.innerText||''));
          return {{
            channel_selected: root.querySelector('{SUPPLY_CHANNEL_SELECT}').closest('.el-select').innerText.includes({json.dumps(fixture["channel_name"])}),
            detail_loaded: !!root.querySelector('{selected}'),
            old_version_visible: !!old?.closest('[data-current="false"]') && !!old.getClientRects().length &&
              !!root.querySelector('[data-current="true"]'),
            version_link: old?.closest('[data-current="false"]')?.innerText.includes({json.dumps(version)}) === true && !old.disabled,
            request_link: !!link?.getClientRects().length && link.innerText.includes({json.dumps(target["request_id"])}),
            forbidden_writes: !writes && !!root.querySelector('[data-testid="supply-execution-admin-link"]') === {json.dumps(not observer)},
            width: {{document:document.documentElement.scrollWidth,body:document.body.scrollWidth,viewport:innerWidth}}
          }};
        }})()""")
        facts["refresh_get_only"] = (len(gets) == len(network) and base + "/" + channel in gets and
                                     set(gets) <= {base, base + "/" + channel})
        width = self.evaluate("innerWidth")
        viewport = next(name for name, pixels, _ in VIEWPORTS if pixels == width)
        role = "observer" if observer else "admin"
        screenshot = self.output / "P1-RP-01" / f"{viewport}-supply-{role}.png"
        screenshot.parent.mkdir(parents=True, exist_ok=True)
        self.evaluate("window.scrollTo(0,0)")
        self.screenshot(screenshot)
        # The version button itself must open the precise old version. No manual correction.
        click_control(old)
        wait_channel_request_history_version(self, version)
        wait_channel_request_history_row(self, fixture, {"协议结果": "已完成", "供应商用量": "最终量已确认", "收费状态": "已结算"})
        facts["history_link"] = self.evaluate(f"!!document.querySelector('{channel_request_history_link(fixture)}')")
        self.click_text("关闭", f"{CHANNEL_REQUEST_HISTORY} .el-dialog__footer button")
        self.wait(f"!document.querySelector('{CHANNEL_REQUEST_HISTORY}') && ![...document.querySelectorAll('.el-overlay')].some(e => e.getClientRects().length)")
        validate_supply_execution(facts, observer=observer, viewport=viewport)
        click_control(request)
        self.check_browser_path("/platform/request-profit", target)
        self.wait(f"""!!document.querySelector('[data-testid="request-profit-summary"]') &&
                       document.querySelector('{REQUEST_LOOKUP_RESULT}')?.innerText.includes({json.dumps(target["request_id"])})""")
        return {"name": "供应与执行工作台选择渠道、查看旧版本、请求下钻和显式 GET 刷新",
                "observer": observer, "supply_execution": facts, "read_count": len(gets),
                "screenshot": str(screenshot.relative_to(self.output))}

    def check_page_width(self, page: str):
        sizes = self.evaluate("({document:document.documentElement.scrollWidth,body:document.body.scrollWidth,viewport:innerWidth})")
        if max(sizes["document"], sizes["body"]) > sizes["viewport"]:
            raise RuntimeError(f"horizontal overflow on {page}: {sizes}")

    def check_exact_reconciliation(self, target: dict[str, str], case_id: str, closed: bool, actions: list[str]) -> str:
        path = "/platform/reconciliations"
        self.check_browser_path(path, target)
        link = RECONCILIATION_ACTIONS + ' a[href^="/platform/reports?"]'
        labels = ["已关闭", "已释放"] if closed else ["待核对"]
        expected = [case_id, *target.values(), *labels]
        self.wait(f"""(()=>{{
          const scope = document.querySelector({json.dumps(EXACT_RECONCILIATION)});
          return scope && {json.dumps(expected)}.every(value => scope.innerText.includes(value)) &&
            !!scope.querySelector('a[href="/platform/reconciliations"]') &&
            document.querySelectorAll({json.dumps(link)}).length === 1 &&
            !scope.querySelector('.el-loading-mask');
        }})()""")
        controls = self.evaluate(f"""[...document.querySelectorAll({json.dumps(RECONCILIATION_ACTIONS + ' button')})]
          .filter(button => button.getClientRects().length)
          .map(button => ({{text: button.innerText.trim(), disabled: button.disabled}}))
          .filter(button => ['提交证据', '释放', '批准'].includes(button.text))""")
        if sorted(button["text"] for button in controls) != sorted(actions) or any(button["disabled"] for button in controls):
            raise RuntimeError(f"unexpected reconciliation actions: {controls}, expected: {actions}")
        response = self.api("/api" + path + "?" + urllib.parse.urlencode(target))
        state, reservation_status = ("closed", "released") if closed else ("open", "pending_reconciliation")
        rows = response["data"]
        if (response["next_cursor"] or len(rows) != 1 or any(rows[0].get(key) != value for key, value in target.items())
                or (rows[0]["id"], rows[0]["state"], rows[0]["reservation_status"]) != (case_id, state, reservation_status)):
            raise RuntimeError("reconciliation did not preserve the exact request, tenant, case, and reservation state")
        self.check_page_width(path)
        return link

    def check_request_reconciliation(self, request_id: str, tenant_id: str, role: str, from_lookup: bool = False) -> dict:
        target = {"request_id": request_id, "tenant_id": tenant_id}
        request_query = {**target, "source": "text"}
        report_path = "/platform/reports?" + urllib.parse.urlencode(request_query)
        api_request = f"/api/platform/requests/{request_id}?" + urllib.parse.urlencode({"tenant_id": tenant_id, "source": "text"})
        if not from_lookup:
            self.navigate(report_path, "按请求 ID 查单")
        self.wait(f"!!document.querySelector({json.dumps(REQUEST_RECONCILIATION_LINK)})")
        original = self.api(api_request)["data"]
        case = original["reconciliation"]
        if not case or case["state"] != "open" or not original["reservation"]:
            raise RuntimeError("failed lookup did not link the original open case and reservation deadline")
        deadlines = [parse_reconciliation_deadline(value) for value in (case["deadline"], original["reservation"]["deadline"])]
        if deadlines[0] != deadlines[1]:
            raise RuntimeError("reconciliation did not use the original reservation deadline")
        case_id = case["id"]
        self.wait(f"document.querySelector({json.dumps(REQUEST_LOOKUP_RESULT)})?.innerText.includes({json.dumps(case_id)})")
        self.click_visible(REQUEST_RECONCILIATION_LINK)
        actions = {"admin": [], "finance_operator": ["提交证据"], "finance_approver": ["释放"]}[role]
        back_link = self.check_exact_reconciliation(target, case_id, closed=False, actions=actions)
        released = role == "finance_approver"
        if released:
            self.click_visible(RECONCILIATION_ACTIONS + ' button')
            self.wait("!!document.querySelector('.el-dialog textarea') && document.body.innerText.includes('释放冻结')")
            self.fill_form_item("处理理由", "验收断流缺量，释放原请求预占")
            self.click_text("确认提交", ".el-dialog button")
            self.wait("!document.querySelector('.el-dialog textarea')")
            self.check_exact_reconciliation(target, case_id, closed=True, actions=[])
            prior_document = self.evaluate("performance.timeOrigin")
            self.cdp.call("Page.reload")
            self.wait(f"performance.timeOrigin !== {json.dumps(prior_document)}")
            back_link = self.check_exact_reconciliation(target, case_id, closed=True, actions=[])
        self.click_visible(back_link)
        self.check_browser_path("/platform/reports", request_query)
        expected_label = "已关闭" if released else "待核对"
        expected = [request_id, case_id, expected_label, "用量缺失", *(["已释放"] if released else [])]
        self.wait(f"""(()=>{{
          const result = document.querySelector({json.dumps(REQUEST_LOOKUP_RESULT)});
          return result && {json.dumps(expected)}.every(value => result.innerText.includes(value));
        }})()""")
        self.check_page_width("/platform/reports")
        result = self.api(api_request)["data"]
        if (result["request_id"], result["tenant_id"], result["source"], result["status"], result["protocol_outcome"]) != (request_id, tenant_id, "text", "failed", "failed") or result["attempts"] != original["attempts"]:
            raise RuntimeError("reconciliation link did not return to the original request and attempt evidence")
        if released:
            settlement = result["settlement"] or {}
            if (result["reconciliation"] != {**case, "state": "closed"}
                    or result["billing_status"] != "released" or result["reservation"]["status"] != "released"
                    or (settlement.get("status"), settlement.get("reason"), settlement.get("charged_amount")) != ("released", "released_reconciliation", "0")
                    or settlement.get("released_amount") != original["reservation"]["amount"]):
                raise RuntimeError("original request did not display a closed case and full manual release")
        elif result["reconciliation"] != case or result["billing_status"] != "pending_reconciliation" or result["settlement"] is not None:
            raise RuntimeError("read-only navigation changed pending reconciliation or billing facts")
        self.evaluate("document.querySelector('.lookup-reconciliation').scrollIntoView({block:'center'})")
        return {"name": f"{role} 双向返回原请求：{'有理由释放，刷新后原核对单关闭' if released else '按角色显示核对操作，导航保持资金待核对'}",
                "request_id": request_id, "reconciliation_id": case_id, "state": result["reconciliation"]["state"],
                "billing_status": result["billing_status"]}

    def create_key_use_playground_and_revoke(self, name: str, model: str) -> dict:
        self.navigate("/keys", "API 密钥")
        self.click_text("创建密钥")
        self.fill('input[placeholder="例如：生产环境服务"]', name)
        self.click_text("允许全部已授权模型", ".el-checkbox")
        self.click_text("创建并显示密钥")
        self.wait("!!document.querySelector('.secret-display')")
        api_key = self.text_value(".secret-display").strip()
        if not api_key.startswith("mg_"):
            raise RuntimeError("one-time API key was not displayed")
        self.click_text("已保存，关闭")
        self.wait("!document.querySelector('.secret-display')")
        self.navigate("/playground", "API 联调")
        if model:
            self.select_form_item("模型", model)
        self.fill('input[placeholder="粘贴当前租户的 API 密钥"]', api_key)
        self.click_text("发送请求")
        self.wait("document.body.innerText.includes('响应接收完成')", 45)
        request_id = self.text_value(".playground-request code").strip()
        if not request_id or not self.text_value(".playground-response").strip() or "模型终态：stop" not in self.evaluate("document.body.innerText"):
            raise RuntimeError("Playground did not produce a completed text response with its actual finish reason")
        settlement_id = settlement_for_request(request_id)
        self.fill_form_item("测试消息", "[[mock:fault=chat_tool_calls]] 查询巴黎天气与 UTC 时间")
        self.click_text("发送请求")
        tool_observations = {}
        tool_request_id = ""
        for viewport, width, height in VIEWPORTS:
            self.viewport(width, height)
            current = self.check_chat_tool_response(viewport)
            if tool_request_id and current["request_id"] != tool_request_id:
                raise RuntimeError("viewport checks accidentally replayed the tool request")
            tool_request_id = current["request_id"]
            tool_observations[viewport] = current
        self.navigate("/requests?request_id=" + urllib.parse.quote(tool_request_id), "调用记录")
        self.wait("document.body.innerText.includes('已结算')")
        self.navigate("/requests?request_id=" + urllib.parse.quote(request_id), "调用记录")
        observation = {"name": "Key 一次性展示、Playground 文本与双工具实际完成并分别结算、随后撤销", "request_id": request_id, "settlement_id": settlement_id, "tool_request_id": tool_request_id, "path": "/requests", "title": self.evaluate("document.title")}
        lookup_failure_ids = {viewport: self.request_lookup_failure(api_key, model) for viewport, _, _ in VIEWPORTS}
        if len(set(lookup_failure_ids.values())) != len(VIEWPORTS):
            raise RuntimeError("the reconciliation scenarios require one separate interrupted request per viewport")
        self.navigate("/keys", "API 密钥")
        self.click_row_action(name, "撤销")
        self.click_text("确认撤销", ".el-message-box button")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(name)})&&x.innerText.includes('已撤销'))")
        api_key = ""
        return {**observation, "tool": tool_observations, "lookup_failure_ids": lookup_failure_ids}

    def check_route_edit_preserves_policy(self, model: str, viewport: str) -> dict:
        source = next(row for row in self.api("/api/platform/models")["data"] if row["public_name"] == model)
        channel = source["bindings"][0]["channel_id"]
        name = f"qa-route-edit-{viewport}-{uuid.uuid4().hex[:10]}"
        model_id = self.api("/api/platform/models", "POST", {
            "public_name": name, "protocol": "openai_chat", "context_limit": 8192,
            "output_limit": 2048, "default_output_limit": 512, "supports_tools": False,
        })["data"]["id"]
        base_binding = {"channel_id": channel, "priority": 0, "weight": 1, "max_inflight": 5}
        bindings = [{**base_binding, "upstream_model": upstream} for upstream in ("qa-edit-a", "qa-edit-b")]
        custom_policy = {"failure_threshold": 2, "open_ms": 1000, "half_open_tokens": 4, "cache_ttl_seconds": 60}
        before = self.api(f"/api/platform/models/{model_id}/bindings", "PUT", {
            "expected_revision": 0, "bindings": bindings, **custom_policy,
        })["data"]["revision"]
        self.navigate("/platform/catalog", "模型与路由")
        self.click_row_action(name, "路由")
        weight = '.cost-binding input[aria-label="路由权重"]'
        self.wait(f"document.querySelectorAll({json.dumps(weight)}).length === 2")
        first_model = self.text_value('.cost-binding input[aria-label="精确上游模型名称"]')
        self.fill(weight, "2")
        self.evaluate(f"document.querySelector({json.dumps(weight)}).blur()")
        self.click_text("校验并发布完整路由", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        current = next(row for row in self.api("/api/platform/models")["data"] if row["id"] == model_id)
        actual = {binding["upstream_model"]: binding["weight"] for binding in current["bindings"] if binding["channel_id"] == channel}
        expected = {"qa-edit-a": 1, "qa-edit-b": 1}
        expected[first_model] = 2
        if actual != expected or current["active_revision"] != before + 1 or any(current[key] != value for key, value in custom_policy.items()):
            raise RuntimeError("route edit did not preserve the two bindings and their advanced policy")
        return {"name": "同一渠道两个上游模型可编辑，仅改变所选权重，保留熔断与缓存策略", "viewport": viewport, "model_id": model_id}

    def check_offer_routing(self, fixture: dict, viewport: str, *, observer: bool = False) -> dict:
        model_id = fixture["model_id"]
        route = f"/platform/offer-routing?model_id={model_id}"
        api = f"{self.base_url}/api/platform/models/{model_id}/offer-routing"
        root = f'[data-testid=offer-detail][data-model-id="{model_id}"]'
        folder = self.output / "P1-UI-02"
        folder.mkdir(parents=True, exist_ok=True)
        role = "observer" if observer else "admin"
        screenshot = folder / f"offer-routing-{role}-{viewport}.png"
        network = []
        self.cdp.network_requests = network
        try:
            self.cdp.call("Network.enable")
            self.navigate(route, "商品与路由")
            self.wait(f"!!document.querySelector({json.dumps(root)})")
            origin = self.evaluate("performance.timeOrigin")
            self.cdp.call("Page.reload")
            self.wait(f"performance.timeOrigin > {origin} && !!document.querySelector({json.dumps(root)})")
            self.check_page_width("offer and routing workbench")
            observation = self.evaluate("""(() => {
                const root = document.querySelector('[data-testid=offer-detail]');
                const candidates = [...root.querySelectorAll('[data-testid=offer-candidate]')];
                const disclosure = root.querySelector('[data-testid=offer-disclosure]')?.innerText || '';
                const policy = root.querySelector('[data-testid=offer-policy]')?.innerText || '';
                return {
                    managed: root.dataset.managed === 'true' && !!root.querySelector('[data-testid=offer-guard]'),
                    revision: Number(root.dataset.revision), edit: !!root.querySelector('[data-testid=offer-edit]'),
                    publication: !!root.querySelector('[data-testid=offer-publication]'),
                    disclosed: ['并非固定 K3','deepseek-chat','glm-4.7-air'].every(m => disclosure.includes(m)),
                    policy: policy.includes('编码（非推理）') && policy.includes('按预占全额结算'),
                    priced: root.querySelector('[data-testid=offer-preview]').innerText.includes('百万 Tokens'),
                    evidence: candidates.filter(c => c.innerText.includes('达到场景门槛')).length,
                    candidates: candidates.map(c => c.querySelector('b')?.innerText).sort(),
                    fits: [...root.querySelectorAll('.panel')].every(p => p.scrollWidth <= p.clientWidth+1),
                }
            })()""")
            if observer:
                # Customer JSON and SSE requests are exercised before this read-only
                # duty account logs in. Replay the original immutable snapshot.
                self.wait("!!document.querySelector('[data-testid=offer-replay]')")
                if not self.evaluate("""(() => {
                    const sample = document.querySelector('[data-testid=offer-replay]').closest('[data-request]');
                    const link = sample.querySelector('a[href]');
                    if (!link) return false;
                    const u = new URL(link.href);
                    return u.pathname === '/platform/reports' && u.searchParams.get('source') === 'text' &&
                        u.searchParams.get('request_id') === sample.dataset.request && !!u.searchParams.get('tenant_id');
                })()"""):
                    raise RuntimeError("observer sample lost its scoped request lookup link")
                self.click_visible('[data-testid=offer-replay]')
                self.wait("""(() => {
                    const result = document.querySelector('[data-testid=offer-replay-result]');
                    return !!result?.querySelector('[data-verdict]') &&
                        !result.closest('.el-overlay')?.getAnimations({subtree:true}).some(a => a.playState === 'running');
                })()""")
                observation["verdict"] = self.evaluate("document.querySelector('[data-testid=offer-replay-result] [data-verdict]').dataset.verdict")
                self.check_page_width("read-only offer replay")
            else:
                self.click_visible('[data-testid=offer-history]')
                self.wait("!!document.querySelector('[data-testid=route-history-dialog] [data-testid=route-offer-managed]')")
                self.click_text("关闭", "[data-testid=route-history-dialog] .el-dialog__footer button")
                self.wait("!document.querySelector('[data-testid=route-history-dialog]')")
                self.evaluate("document.querySelector('[data-testid=offer-policy]').scrollIntoView({block:'center'})")
            validate_offer_routing(observation, fixture["offer_revision"], observer=observer)
            self.screenshot(screenshot)
        finally:
            self.cdp.call("Network.disable")
            self.cdp.network_requests = None
        if (sum(address == api for _, address in network) < 2 or
                observer and not any(address.startswith(api + "/") for _, address in network) or
                any(method != "GET" or not address.startswith(self.base_url + "/") for method, address in network)):
            raise RuntimeError("offer workbench did not use read-only same-origin requests")
        return {"name": "商品定位、刷新、公开披露、候选质量与路由回放" if observer else "商品定位、刷新、候选与受管路由历史",
                "role": role, "viewport": viewport, "model_id": model_id,
                "screenshot": str(screenshot.relative_to(self.output)), **observation}

    def check_k3_route_history(self, fixture: dict, viewport: str, *, observer: bool = False) -> dict:
        self.navigate("/platform/catalog", "模型与路由")
        history = f'button[data-route-history="{fixture["model_id"]}"]'
        self.wait(f"!!document.querySelector({json.dumps(history)}) && !document.querySelector('.el-loading-mask')")
        observation = self.evaluate("""(selector => {
            const open = document.querySelector(selector);
            open.scrollIntoView({block:'center', inline:'center'});
            const row = open.closest('.el-table__row');
            const edit = row.querySelector('button[data-route-edit]');
            const notice = row.querySelector('[data-testid=route-catalog-managed]');
            const r = notice?.getBoundingClientRect();
            return {edit_disabled: edit ? edit.disabled && !!edit.getClientRects().length : null,
                    catalog_notice: !!r && r.width > 0 && r.height > 0 && r.left >= 0 && r.right <= innerWidth &&
                        r.top >= 0 && r.bottom <= innerHeight && notice.innerText.includes('商品发布流程')};
        })(""" + json.dumps(history) + ")")
        network = []
        self.cdp.network_requests = network
        try:
            self.cdp.call("Network.enable")
            self.click_visible(history)
            self.wait("""(() => {
                const root = document.querySelector('[data-testid=route-history-dialog]');
                return root?.querySelector('[data-route-revision].active') &&
                    !root.querySelector('.el-loading-mask,.el-alert--error') &&
                    !root.closest('.el-overlay')?.getAnimations({subtree:true}).some(a => a.playState === 'running');
            })()""")
            # Measure after scrolling, so the evidence actually includes the
            # old revision and its disabled rollback action on narrow screens.
            observation.update(self.evaluate("""(() => {
                const root = document.querySelector('[data-testid=route-history-dialog]');
                const list = root.querySelector('.route-history-list');
                list.scrollTop = list.scrollHeight;
                const notice = root.querySelector('[data-testid=route-offer-managed]');
                const older = list.querySelector('[data-route-revision="1"]');
                const visible = (element, ...parents) => {
                    if (!element?.checkVisibility({visibilityProperty:true, opacityProperty:true})) return false;
                    const rects = [element, ...parents].map(e => e.getBoundingClientRect());
                    return Math.max(0, ...rects.map(r => r.left)) < Math.min(innerWidth, ...rects.map(r => r.right)) &&
                           Math.max(0, ...rects.map(r => r.top)) < Math.min(innerHeight, ...rects.map(r => r.bottom));
                };
                const rows = [...list.querySelectorAll('[data-route-revision]')].map(row => {
                    const buttons = row.querySelectorAll('button');
                    const button = buttons[0];
                    return {revision: Number(row.dataset.routeRevision), active: row.classList.contains('active'),
                            disabled: !button ? null : buttons.length === 1 && button.disabled &&
                                !!button.getClientRects().length && button.matches('[aria-label^="激活路由版本"]')};
                });
                return {notice: visible(notice, root) && notice.innerText.includes('商品发布流程'),
                        older_visible: visible(older?.querySelector('button') || older, list, root),
                        fits: [root, list].every(e => e.scrollWidth <= e.clientWidth + 1), rows};
            })()"""))
            validate_k3_route_history(observation, fixture["offer_revision"], observer=observer)
            self.check_page_width("K3 route history")
        finally:
            self.cdp.call("Network.disable")
            self.cdp.network_requests = None
        history_path = f"/api/platform/models/{fixture['model_id']}/route-revisions"
        if (not any(address == self.base_url + history_path for _, address in network) or
                any(method != "GET" or not address.startswith(self.base_url + "/") for method, address in network)):
            raise RuntimeError("K3 route history did not use read-only same-origin requests")
        folder = self.output / "P1-UI-02"
        folder.mkdir(parents=True, exist_ok=True)
        role = "observer" if observer else "admin"
        screenshot = folder / f"k3-route-history-{role}-{viewport}.png"
        self.screenshot(screenshot)
        self.click_text("关闭", "[data-testid=route-history-dialog] .el-dialog__footer button")
        self.wait("!document.querySelector('[data-testid=route-history-dialog]')")
        name = "值班角色可读 K3 路由历史且没有编辑或切换按钮" if observer else "K3 模型和路由历史展示商品发布提示，禁用普通编辑和版本切换"
        return {"name": name, "role": role, "viewport": viewport,
                "model_id": fixture["model_id"], "screenshot": str(screenshot.relative_to(self.output)), **observation}

    def check_route_history_rollback(self, model: str) -> dict:
        rows = self.api("/api/platform/models")["data"]
        selected = next((row for row in rows if row.get("public_name") == model), None)
        if not selected:
            raise RuntimeError("Chat model is missing before route history check")
        model_id = selected["id"]
        before = int(selected["active_revision"])
        history_before = self.api(f"/api/platform/models/{model_id}/route-revisions")["data"]
        fresh = max((int(row["revision"]) for row in history_before), default=0) + 1
        self.navigate("/platform/catalog", "模型与路由")
        self.click_row_action(model, "路由")
        self.wait("document.body.innerText.includes('路由配置') && [...document.querySelectorAll('.el-dialog button')].some(x=>x.innerText.includes('校验并发布完整路由')&&!x.disabled)")
        self.click_text("校验并发布完整路由", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        published = self.api("/api/platform/models")["data"]
        current = next(row for row in published if row.get("id") == model_id)
        if int(current["active_revision"]) != fresh:
            raise RuntimeError("route editor reused immutable history instead of allocating MAX+1")
        self.click_row_action(model, "历史")
        self.wait("!!document.querySelector('[data-testid=route-history-dialog]')")
        self.wait(f"!!document.querySelector('[data-route-revision=\"{fresh}\"].active') && !!document.querySelector('[data-route-revision=\"{before}\"]')")
        history = self.api(f"/api/platform/models/{model_id}/route-revisions")["data"]
        if not any(int(row["revision"]) == fresh and row["active"] for row in history) or not any(int(row["revision"]) == before for row in history):
            raise RuntimeError("route history API omitted the published or rollback revision")
        browser_text = self.evaluate("document.body.innerText")
        if "test-only" not in browser_text or "embedded_adapter" not in browser_text or "版本号可以下降" not in browser_text:
            raise RuntimeError("route history does not expose its immutable/test-only boundary")
        self.click_text("回退到此版本", f"[data-route-revision=\"{before}\"] button")
        self.click_text("确认激活此版本", ".el-message-box button")
        self.wait(f"!!document.querySelector('[data-route-revision=\"{before}\"].active') && !document.querySelector('[data-route-revision=\"{fresh}\"].active')")
        activated = self.api(f"/api/platform/models/{model_id}/route-revisions")["data"]
        active = [int(row["revision"]) for row in activated if row["active"]]
        if active != [before]:
            raise RuntimeError(f"non-monotonic route rollback did not persist: {active}")
        observation = self.evaluate("(()=>({scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth,viewport:innerWidth}))()")
        if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
            raise RuntimeError(f"route history has horizontal overflow: {observation}")
        folder = self.output / "P1-UI-02"
        folder.mkdir(parents=True, exist_ok=True)
        viewport = "mobile390" if observation["viewport"] == 390 else "desktop"
        screenshot = folder / f"route-history-{viewport}.png"
        self.screenshot(screenshot)
        self.click_text("关闭", "[data-testid=route-history-dialog] button")
        self.wait("!document.querySelector('[data-testid=route-history-dialog]')")
        return {"name": f"真实 UI 发布新版本 {fresh}、读取不可变历史并显式回退到较小 active 版本 {before}（{viewport}）", "model_id": model_id, "published_revision": fresh, "active_revision": before, "screenshot": str(screenshot.relative_to(self.output))}

    def create_credit(self, tenant: str, business_ref: str):
        self.navigate("/platform/credits", "人工核款")
        self.click_text("录入核款单")
        self.select_form_item("客户", tenant)
        self.fill_form_item("真实收款业务号", business_ref)
        self.fill_form_item("付费 / 未知到账币数量", "1")
        self.fill_form_item("实付法币金额", "1")
        self.fill_form_item("受控财务凭证引用", "phase1-browser-controlled-proof")
        self.click_text("确认提交", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(business_ref)})&&x.innerText.includes('待审批'))")

    def approve_credit(self, business_ref: str):
        self.navigate("/platform/credits", "人工核款")
        self.click_row_action(business_ref, "审批入账")
        self.click_text("核实并批准", ".el-message-box button")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(business_ref)})&&x.innerText.includes('已批准'))")

    def create_refund(self, tenant: str, settlement_id: str) -> str:
        self.navigate("/platform/refunds", "消费退款")
        existing_ids = {row["id"] for row in self.api("/api/platform/refunds")["data"]}
        self.click_text("申请钱包退款")
        self.select_form_item("客户", tenant)
        self.fill_form_item("原消费结算单 ID", settlement_id)
        self.fill_form_item("退回钱包币数", "0.000001")
        self.fill_form_item("退款原因", "isolated phase-one browser refund")
        self.click_text("确认提交", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        created = [row["id"] for row in self.api("/api/platform/refunds")["data"]
                   if row["id"] not in existing_ids and row["settlement_id"] == settlement_id]
        if len(created) != 1:
            raise RuntimeError("could not identify the refund created through the console")
        self.wait(f"document.body.innerText.includes({json.dumps(created[0][:8])})")
        return created[0]

    def approve_refund(self, refund_id: str):
        self.navigate("/platform/refunds", "消费退款")
        self.click_row_action(refund_id[:8], "批准退款")
        self.click_text("核实并批准", ".el-message-box button")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(refund_id[:8])})&&x.innerText.includes('已批准'))")

    def create_pending_wallet_orders(self, tenant: str, settlement_id: str) -> list[dict]:
        credit_ref = f"qa-pending-{uuid.uuid4().hex[:12]}"
        credit = self.api("/api/platform/credits", "POST", {
            "tenant_id": tenant, "business_ref": credit_ref, "amount": "1000000",
            "basis_kind": "paid", "fiat_currency": "CNY", "fiat_amount": "1000000",
            "proof_ref": "isolated-pending-order-evidence",
        }, uuid.uuid4().hex)["data"]
        refund = self.api("/api/platform/refunds", "POST", {
            "tenant_id": tenant, "settlement_id": settlement_id, "amount": "1",
            "reason": "isolated pending refund evidence",
        }, uuid.uuid4().hex)["data"]
        return [
            {"resource": "credits", "title": "人工核款", "id": credit["id"], "search": credit_ref},
            {"resource": "refunds", "title": "消费退款", "id": refund["id"], "search": refund["id"][:8]},
        ]

    def terminate_pending_wallet_orders(self, orders: list[dict], action: str) -> dict:
        label, state = {"reject": ("拒绝", "rejected"), "withdraw": ("撤销", "withdrawn")}[action]
        actor = self.api("/api/me")["data"]["user"]["id"]
        for order in orders:
            path = f"/platform/{order['resource']}"
            self.navigate(path, order["title"])
            self.click_row_action(order["search"], label)
            dialog = '[data-testid="pending-order-termination-dialog"]'
            self.wait(f"!!document.querySelector({json.dumps(dialog)})")
            reason = "isolated browser order " + action
            self.fill(dialog + ' textarea[aria-label="终止原因"]', reason)
            self.click_text("确认" + label, dialog + " button")
            self.wait(f"!document.querySelector({json.dumps(dialog)})")
            current = next(row for row in self.api("/api" + path)["data"] if row["id"] == order["id"])
            if (current["state"], current["terminal_actor"], current["terminal_reason"]) != (state, actor, reason) or not current["terminal_at"]:
                raise RuntimeError(f"pending order {action} did not round-trip its terminal receipt")
        return {"name": f"待审批核款和消费退款均通过界面完成{label}，回读终态、操作人及原因"}

    def prepare_ineligible_cash_refunds(self, tenant: str) -> dict:
        fixture = uuid.uuid4().hex[:12]
        email = f"qa-cash-maker-{fixture}@example.com"
        passphrase = uuid.uuid4().hex
        maker = self.api("/api/platform/users", "POST", {
            "email": email, "password": passphrase, "platform_role": "finance_operator",
        })["data"]["id"]
        sources = self.api(f"/api/platform/wallet-sources?tenant_id={tenant}")["data"]
        lots = [row["lot_id"] for row in sources if row["refund_class"] == "cash_original" and int(row["available_amount"]) > 0]
        if len(lots) < len(VIEWPORTS):
            raise RuntimeError("cash refund acceptance requires two funded sources")
        rows = {}
        account = Browser(self.base_url, self.output)
        try:
            account.last_login = self.last_login
            account.login(email, passphrase)
            account.reauth(passphrase)
            for index, (viewport, _, _) in enumerate(VIEWPORTS):
                rows[viewport] = account.api("/api/platform/cash-refunds", "POST", {
                    "tenant_id": tenant, "lot_id": lots[index], "business_ref": f"qa-cash-{fixture}-{viewport}",
                    "reason": "isolated original cash refund", "request_id": "",
                }, uuid.uuid4().hex)["data"]
        finally:
            self.last_login = max(self.last_login, account.last_login)
            account.close()
        self.api(f"/api/platform/users/{maker}/role", "PATCH", {
            "expected_platform_role": "finance_operator", "platform_role": "none",
        })
        return rows

    def close_ineligible_cash_refund(self, order: dict) -> dict:
        self.navigate("/platform/cash-refunds", "现金退款")
        self.click_row_action(order["business_ref"], "关闭待审批单")
        dialog = '[data-testid="cash-refund-action-dialog"]'
        visible = f"!!document.querySelector({json.dumps(dialog)})?.getClientRects().length"
        self.wait(visible)
        reason = "isolated maker removed from the finance role"
        self.fill(dialog + ' textarea[aria-label="关闭原因"]', reason)
        self.click_text("确认关闭", dialog + " button")
        self.wait(f"!({visible})")
        self.click_row_action(order["business_ref"], "详情")
        self.wait(f"[...document.querySelectorAll('.el-drawer')].some(x=>x.getClientRects().length&&x.innerText.includes({json.dumps(reason)}))")
        receipt = self.api(f"/api/platform/cash-refunds/{order['id']}")["data"]
        actor = self.api("/api/me")["data"]["user"]["id"]
        if (receipt["state"], receipt["reason"], receipt["ineligible_close_reason"], receipt["ineligible_closed_by"]) != ("cancelled", order["reason"], reason, actor) or not receipt["ineligible_closed_at"] or receipt.get("hold_journal_id") or receipt.get("release_journal_id"):
            raise RuntimeError("cash refund close did not preserve the original unfrozen order and its receipt")
        return {"name": "独立审批人关闭原制单人失去资格的待审批现金退款，读回关闭原因、操作人和无冻结事实"}

    def reissue_cash_refund(self, order: dict) -> dict:
        replacement = self.api("/api/platform/cash-refunds", "POST", {
            "tenant_id": order["tenant_id"], "lot_id": order["lot_id"], "business_ref": order["business_ref"] + "-replacement",
            "reason": "isolated replacement cash refund", "request_id": "",
        }, uuid.uuid4().hex)["data"]
        if replacement["state"] != "requested" or replacement["lot_id"] != order["lot_id"] or replacement["id"] == order["id"] or replacement["maker"] == order["maker"]:
            raise RuntimeError("eligible replacement maker could not reissue on the original source")
        return {"name": "合格制单人使用新业务号对同一付费来源重新制单"}

    def check_platform_account_role(self, width: int, height: int) -> dict:
        fixture = uuid.uuid4().hex[:12]
        email = f"qa-platform-role-{fixture}@example.com"
        passphrase = uuid.uuid4().hex
        tenant = self.api("/api/platform/tenants", "POST", {
            "name": f"qa-role-tenant-{fixture}", "owner_email": email,
            "owner_password": passphrase, "model_ids": [],
        })["data"]["id"]
        account = Browser(self.base_url, self.output)
        try:
            account.viewport(width, height)
            account.last_login = self.last_login
            account.login(email, passphrase)
            before = account.api("/api/me")["data"]
            if before["user"]["platform_role"] != "none" or before["tenant"]["id"] != tenant or before["tenant"]["role"] != "owner":
                raise RuntimeError("platform role fixture did not start as a customer owner")

            self.navigate("/platform/users", "平台账号")
            self.click_row_action(email, "修改角色")
            dialog = '[data-testid="platform-role-dialog"]'
            self.wait(f"!!document.querySelector({json.dumps(dialog)})")
            self.select_form_item("新平台角色", "财务审批")
            self.click_text("确认修改", dialog + " button")
            self.wait(f"!document.querySelector({json.dumps(dialog)})")
            self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(email)})&&x.innerText.includes('财务审批'))")
            accounts = self.api("/api/platform/users")["data"]
            updated = next(row for row in accounts if row["email"] == email)
            if (updated["id"], updated["platform_role"], updated["status"]) != (before["user"]["id"], "finance_approver", "active"):
                raise RuntimeError("role update did not round-trip the original account and its new role")

            old_status = account.evaluate("fetch('/api/me', {credentials:'include',cache:'no-store'}).then(response=>response.status)")
            if old_status != 401:
                raise RuntimeError("the old login remained valid after the platform role change")
            account.login(email, passphrase)
            current = account.api("/api/me")["data"]
            if current["user"]["platform_role"] != "finance_approver" or current["tenant"]["id"] != tenant or current["tenant"]["role"] != "owner":
                raise RuntimeError("new login did not inherit its revised platform role and original tenancy")
            account.navigate("/platform/credits", "人工核款")
        finally:
            self.last_login = max(self.last_login, account.last_login)
            account.close()
        return {"name": "管理员实际修改现有账号的角色，回读财务审批权限，旧会话失效，重新登录后保留原租户所有者角色"}

    def check_platform_observer(self, k3_fixture: dict | None = None, supply_fixture: dict | None = None, trial_fixture: dict | None = None) -> dict:
        route_checks = []
        fixture = uuid.uuid4().hex[:12]
        email = f"qa-platform-observer-{fixture}@example.com"
        passphrase = uuid.uuid4().hex
        tenant = self.api("/api/platform/tenants", "POST", {
            "name": f"qa-observer-tenant-{fixture}", "owner_email": email,
            "owner_password": passphrase, "model_ids": [],
        })["data"]["id"]
        account = Browser(self.base_url, self.output)
        try:
            account.last_login = self.last_login
            account.login(email, passphrase)
            before = account.api("/api/me")["data"]
            if before["user"]["platform_role"] != "none" or before["tenant"]["id"] != tenant:
                raise RuntimeError("observer fixture did not start as a customer owner")
            self.navigate("/platform/users", "平台账号")
            self.click_row_action(email, "修改角色")
            dialog = '[data-testid="platform-role-dialog"]'
            self.wait(f"!!document.querySelector({json.dumps(dialog)})")
            self.select_form_item("新平台角色", "平台只读值班")
            self.click_text("确认修改", dialog + " button")
            self.wait(f"!document.querySelector({json.dumps(dialog)})")
            self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(email)})&&x.innerText.includes('平台只读值班'))")
            account.login(email, passphrase)
            current = account.api("/api/me")["data"]
            if current["user"]["platform_role"] != "platform_observer" or current["tenant"]["id"] != tenant:
                raise RuntimeError("new login did not inherit the observer platform role")
            account.navigate("/platform/gateway-monitor", "网关监控")
            account.wait("!!document.querySelector('[data-testid=\"gateway-impact\"]')")
            if account.evaluate("document.querySelector('[data-testid=\"gateway-impact-refresh\"]')===null"):
                raise RuntimeError("observer gateway monitor lost its read-only refresh control")
            account.click_visible('[data-testid="quality-tab"]')
            account.wait("!!document.querySelector('.quality')")
            for path, expected in [("/platform/reports", "运营与成本报表"), ("/platform/alerts", "经营告警"), ("/platform/channels", "上游渠道"), ("/platform/users", "平台账号")]:
                account.navigate(path, expected)
                if path == "/platform/users" and account.evaluate("[...document.querySelectorAll('button')].some(x=>x.innerText.trim()==='修改角色')"):
                    raise RuntimeError("observer can see the platform role write action")
                if path == "/platform/channels" and account.evaluate("[...document.querySelectorAll('button')].some(x=>['更新','探测','停用','启用','接入上游网关'].includes(x.innerText.trim()))"):
                    raise RuntimeError("observer can see channel write actions")
            if account.evaluate("fetch('/api/platform/credits',{credentials:'include',cache:'no-store'}).then(response=>response.status)") != 403:
                raise RuntimeError("observer reached the finance credit ledger")
            if supply_fixture:
                for viewport, width, height in VIEWPORTS:
                    account.viewport(width, height)
                    route_checks.append(account.check_supply_execution(supply_fixture, gateway=trial_fixture, observer=True))
            if k3_fixture:
                for viewport, width, height in VIEWPORTS:
                    account.viewport(width, height)
                    route_checks.append(account.check_k3_route_history(k3_fixture, viewport, observer=True))
                    route_checks.append(account.check_offer_routing(k3_fixture, viewport, observer=True))
        finally:
            self.last_login = max(self.last_login, account.last_login)
            account.close()
        return {"name": "管理员把账号改为平台只读值班；重新登录可读网关监控与审计页，页面无渠道或角色写按钮，财务接口保持 403", "route_history": route_checks}

    def check_tenant_ownership_transfer(self) -> dict:
        fixture = uuid.uuid4().hex[:12]
        tenant_name = f"qa-owner-transfer-{fixture}"
        from_email = f"qa-from-{fixture}@example.com"
        to_email = f"qa-to-{fixture}@example.com"
        from_password, to_password = (uuid.uuid4().hex for _ in range(2))
        tenant = self.api("/api/platform/tenants", "POST", {
            "name": tenant_name, "owner_email": from_email, "owner_password": from_password, "model_ids": [],
        })["data"]["id"]
        self.api(f"/api/platform/tenants/{tenant}/members", "POST", {
            "email": to_email, "password": to_password, "role": "member",
            "allow_all_models": False, "model_ids": [],
        })
        self.logout()
        self.login(from_email, from_password)
        self.reauth(from_password)
        self.navigate("/members", "成员与权限")
        self.click_row_action(to_email, "交接所有权")
        dialog = '[data-testid="ownership-transfer-dialog"]'
        self.wait(f"!!document.querySelector({json.dumps(dialog)})")
        self.click_text("确认交接", dialog + " button")
        self.wait("location.pathname !== '/members' && !!document.querySelector('.app-shell')")
        original = self.api("/api/me")["data"]
        if original["tenant"]["id"] != tenant or original["tenant"]["role"] != "member":
            raise RuntimeError("old owner did not become a member after the console transfer")
        self.logout()
        self.login(to_email, to_password)
        self.navigate("/members", "成员与权限")
        new = self.api("/api/me")["data"]
        members = {row["email"]: row for row in self.api("/api/members")["data"]}
        if new["tenant"]["id"] != tenant or new["tenant"]["role"] != "owner" or not members[to_email]["allow_all_models"] or members[from_email]["role"] != "member":
            raise RuntimeError("recipient did not receive the expected tenant owner permissions")
        return {"name": "实际交接给现有成员，旧所有者退出成员管理并回读普通成员角色，接任者可管理租户成员"}

    def create_voucher_batch(self, purpose: str) -> str:
        self.navigate("/platform/vouchers", "运营赠额券")
        self.wait("[...document.querySelectorAll('button')].some(x=>x.innerText.includes('发行批次')&&!x.disabled)")
        self.click_text("发行批次")
        self.fill_form_item("每张面额", "1.25")
        self.fill_form_item("数量（1—100）", "1")
        expires = (dt.datetime.now(dt.timezone.utc) + dt.timedelta(days=2)).replace(microsecond=0).isoformat().replace("+00:00", "Z")
        self.fill_form_item("过期时间", expires)
        self.fill_form_item("用途受控编号", purpose)
        self.fill_form_item("操作理由", "isolated phase-one browser acceptance")
        self.click_text("确认提交", ".el-dialog button")
        self.wait("!!document.querySelector('.commerce-codes textarea')")
        code = self.text_value(".commerce-codes textarea").strip()
        if not code:
            raise RuntimeError("one-time voucher was not returned")
        self.click_text("已保存，清除并关闭", ".el-dialog button")
        self.wait("!document.querySelector('.commerce-codes')")
        return code

    def approve_voucher_batch(self, purpose: str):
        self.navigate("/platform/vouchers", "运营赠额券")
        self.click_row_action(purpose, "独立审批")
        self.click_text("确认提交", ".el-dialog button")
        self.wait("!!document.querySelector('.el-dialog .el-alert--success')")
        self.click_text("关闭", ".el-dialog button")
        self.wait(f"document.body.innerText.includes({json.dumps(purpose)})")

    def redeem_voucher(self, code: str):
        self.navigate("/wallet", "钱包与流水")
        self.click_text("兑换运营赠额")
        self.fill_form_item("完整兑换券", code)
        self.click_text("确认提交", ".el-dialog button")
        self.wait("document.body.innerText.includes('本次已入账')")
        self.click_text("关闭", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        self.wait("document.body.innerText.includes('兑换明细核查') && document.body.innerText.includes('来源回执')")

    def download_report_csv(self, directory: pathlib.Path) -> dict:
        directory.mkdir(parents=True, exist_ok=True)
        self.cdp.call("Browser.setDownloadBehavior", {"behavior": "allow", "downloadPath": str(directory), "eventsEnabled": True})
        self.navigate("/platform/reports", "经营报表与对账导出")
        self.click_text("下载 CSV")
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            files = [path for path in directory.glob("*.csv") if path.stat().st_size > 0]
            if files and not list(directory.glob("*.crdownload")):
                path = files[0]
                raw = path.read_bytes()
                first = raw.removeprefix(b"\xef\xbb\xbf").splitlines()[0].decode("utf-8", errors="replace")
                if "request" not in first and "请求" not in first:
                    raise RuntimeError("downloaded CSV is not request-level evidence")
                return {"name": "请求级 CSV 实际下载成功", "file": str(path.relative_to(self.output)), "bytes": len(raw), "sha256": hashlib.sha256(raw).hexdigest()}
            time.sleep(0.1)
        raise RuntimeError("request-level CSV did not download")

    def publish_models(self, models: list[str]):
        for model in models:
            self.navigate("/platform/catalog", "模型与路由")
            self.click_row_action(model, "公开设置")
            self.wait("!!document.querySelector('.publication-summary')")
            checked = self.evaluate("document.querySelector('.el-dialog .el-switch__input')?.getAttribute('aria-checked') === 'true'")
            if not checked:
                self.evaluate("document.querySelector('.el-dialog .el-switch')?.click()")
                self.click_text("保存公开设置", ".el-dialog button")
                self.wait("document.querySelector('.publication-summary')?.innerText.includes('已公开')")
            self.click_text("关闭", ".el-dialog button")
            self.wait("!document.querySelector('.el-dialog')")

    def enable_voucher_policy(self):
        self.navigate("/platform/vouchers", "兑换能力开关")
        self.wait("!!document.querySelector('.voucher-policy .el-switch__input')")
        enabled = self.evaluate("document.querySelector('.voucher-policy .el-switch__input').getAttribute('aria-checked') === 'true'")
        if not enabled:
            self.evaluate("document.querySelector('.voucher-policy .el-switch')?.click()")
            self.click_text("保存策略", ".voucher-policy button")
            self.wait("document.querySelector('.voucher-policy')?.innerText.includes('当前有效能力：已开启')")

    def create_procurement_account(self, label: str) -> str:
        self.navigate("/platform/procurement", "采购账户与对账")
        self.click_text("新增采购账户")
        self.fill_form_item("采购账户名称", label)
        self.fill_form_item("供应商 / 聚合平台标识", "phase1-browser-mock")
        self.fill_form_item("累计采购预算上限", "100")
        self.click_text("确认提交", ".el-dialog button")
        self.wait("document.body.innerText.includes('已取得原操作的持久结果')")
        self.click_text("关闭", ".el-dialog button")
        self.wait("!document.querySelector('.el-dialog')")
        account_id = self.evaluate(f"(()=>{{const row=[...document.querySelectorAll('.el-table__row')].find(x=>x.innerText.includes({json.dumps(label)}));const e=row&&row.querySelector('.mono[title]');return e?e.getAttribute('title'):''}})()")
        if not account_id:
            raise RuntimeError("created procurement account ID was not projected")
        return account_id

    def create_budget_alert(self, account_id: str, label: str):
        self.navigate("/platform/alerts", "经营告警")
        self.click_text("新建规则")
        self.select_form_item("规则种类", "采购登记预算不足")
        self.fill('input[aria-label="告警目标资源 UUID"]', account_id)
        self.fill('input[aria-label="告警规则名称"]', label)
        self.click_text("启用", ".el-dialog .el-radio-button")
        self.fill('input[aria-label="预算触发阈值"]', "1000000")
        self.fill('input[aria-label="预算恢复阈值"]', "1000000")
        self.click_text("创建规则", ".el-dialog button")
        self.wait("!!document.querySelector('.receipt-id')")
        self.evaluate("document.querySelector('.el-dialog .el-dialog__headerbtn')?.click()")
        self.wait("!document.querySelector('.el-dialog')")

    def acknowledge_budget_alert(self, label: str):
        self.navigate("/platform/alerts", "经营告警")
        self.click_text("当前告警", ".el-tabs__item")
        self.wait(f"[...document.querySelectorAll('.el-table__row')].some(x=>x.innerText.includes({json.dumps(label)}))", 150)
        self.click_row_action(label, "详情 / 事件")
        self.wait("[...document.querySelectorAll('.ack-area button')].some(x=>x.innerText.includes('共同确认')&&!x.disabled)")
        self.click_text("共同确认")
        self.wait("document.body.innerText.includes('共同确认已记录')")
        return {"name": "预算阈值触发站内告警、读取事件并完成共同确认", "rule_label": label}

    def page_checks(self, path: str, expected: str):
        self.navigate(path, expected)
        return self.evaluate("({path:location.pathname,title:document.title,viewport:window.innerWidth,scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth,hasError:!!document.querySelector('.el-alert--error'),errorText:document.querySelector('.el-alert--error')?.textContent||'',hasContent:document.body.innerText.length>20})")

    def screenshot(self, path: pathlib.Path):
        result = self.cdp.call("Page.captureScreenshot", {"format": "png", "fromSurface": True})
        path.write_bytes(base64.b64decode(result["data"]))

    def close(self):
        try:
            self.cdp.close()
        finally:
            self.process.terminate()
            try:
                self.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait()
            subprocess.run(["rm", "-rf", "--", str(self.profile)], check=True)


ADMIN_PAGES = (
    ("/platform/tenants", "客户与成员"), ("/platform/users", "平台账号"),
    ("/platform/channels", "上游渠道"), ("/platform/catalog", "模型与路由"),
    ("/platform/offer-routing", "商品与路由"),
    ("/platform/prices", "售价版本"), ("/platform/price-groups", "价格组与租户定价"),
    ("/platform/procurement", "采购账户与对账"), ("/platform/credits", "人工核款"),
    ("/platform/refunds", "消费退款"), ("/platform/reconciliations", "收费核对"),
    ("/platform/alerts", "经营告警"), ("/platform/reports", "运营与成本报表"),
    ("/platform/audit", "操作审计"), ("/platform/cash-refunds", "现金退款"),
    ("/platform/wallet-sources", "资金来源与核对"), ("/platform/vouchers", "运营赠额券"),
    ("/platform/payments", "支付与商品"), ("/platform/recovery", "恢复核对"),
)
CUSTOMER_PAGES = (
    ("/", "工作台"), ("/keys", "API 密钥"), ("/members", "成员与权限"),
    ("/models", "模型与价格"), ("/wallet", "钱包与流水"),
    ("/requests", "调用记录"), ("/playground", "API 联调"),
    ("/reports", "用量与资金报表"), ("/periodic-budget", "周期预算"),
    ("/payments", "充值订单"),
)


def check_expected_alert(browser: Browser, path: str, expected: str) -> dict:
    observation = browser.page_checks(path, expected)
    if observation["path"] != urllib.parse.urlsplit(path).path or not observation["hasError"]:
        raise RuntimeError(f"expected guarded page alert: {path} {observation}")
    if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
        raise RuntimeError(f"horizontal page overflow: {path} {observation}")
    return {"name": f"{path}: 按合同显示目标缺失保护，无横向溢出", **observation}


def start_ui_mock(app_container: str, image: str) -> tuple[str, pathlib.Path]:
    inspection = subprocess.run(["docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", app_container], text=True, capture_output=True, check=True)
    networks = json.loads(inspection.stdout)
    network = sorted(networks)[0]
    config_dir = pathlib.Path(tempfile.mkdtemp(prefix="ui-mock-", dir="/Users/vchive/.cache/moni-phase1-browser"))
    config = config_dir / "config.json"
    models = ["chat", "responses", "messages", "embeddings", "rerank", "gemini", "deepseek-chat", "glm-4.7-air"]
    config.write_text(json.dumps({"candidates": {"a": {"secret": "phase1-a-secret", "models": models, "ttfb_ms": 1, "event_interval_ms": 1, "output_tokens": 8, "default_fault": "reject_429"}, "b": {"secret": "phase1-b-secret", "models": models, "ttfb_ms": 1, "event_interval_ms": 1, "output_tokens": 8, "default_fault": ""}}}), encoding="utf-8")
    config.chmod(0o600)
    container = "moni-phase1-ui-mock-" + uuid.uuid4().hex[:12]
    try:
        subprocess.run(["docker", "create", "--name", container, "--network", network, "--network-alias", "phase1-mock-upstream", "--entrypoint", "/usr/local/bin/mock-upstream", "-e", "MOCK_UPSTREAM_ENABLE=1", image, "--config", "/etc/moni/mock-upstream.json", "--addr", ":8090", "--allow-directives"], text=True, capture_output=True, check=True)
        raw = config.read_bytes()
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode="w") as bundle:
            info = tarfile.TarInfo("moni/mock-upstream.json")
            info.size = len(raw)
            info.mode = 0o644
            bundle.addfile(info, io.BytesIO(raw))
        subprocess.run(["docker", "cp", "-", container + ":/etc"], input=archive.getvalue(), capture_output=True, check=True)
        subprocess.run(["docker", "start", container], text=True, capture_output=True, check=True)
        for _ in range(60):
            ready = subprocess.run(["docker", "exec", container, "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8090/health"], capture_output=True)
            if ready.returncode == 0:
                return container, config_dir
            time.sleep(0.2)
        raise RuntimeError("browser mock did not become ready")
    except Exception:
        subprocess.run(["docker", "rm", "-f", container], capture_output=True)
        shutil.rmtree(config_dir)
        raise


def stop_ui_mock(runtime: tuple[str, pathlib.Path] | None):
    if not runtime:
        return
    container, config_dir = runtime
    subprocess.run(["docker", "rm", "-f", container], capture_output=True, check=True)
    shutil.rmtree(config_dir)


def docker_output(*args: str) -> str:
    return subprocess.run(["docker", *args], text=True, capture_output=True, check=True).stdout.strip()


def final_runtime_metadata(root: pathlib.Path, commit: str, app_container: str, worker_container: str, mock_image: str) -> dict:
    if not mock_image:
        raise RuntimeError("final browser evidence requires the app image for the isolated UI mock")
    tree = subprocess.run(["git", "rev-parse", "HEAD^{tree}"], cwd=root, text=True, capture_output=True, check=True).stdout.strip()
    app_image = docker_output("inspect", "--format", "{{.Image}}", app_container)
    worker_image = docker_output("inspect", "--format", "{{.Image}}", worker_container)
    ui_mock_image = docker_output("image", "inspect", "--format", "{{.Id}}", mock_image)
    if not app_image or len({app_image, worker_image, ui_mock_image}) != 1:
        raise RuntimeError("final app, worker and UI mock must use the same runtime image")
    raw_labels = docker_output("image", "inspect", "--format", "{{json .Config.Labels}}", app_image)
    labels = json.loads(raw_labels or "{}")
    expected = {
        "ai.moni.phase1.source-commit": commit,
        "ai.moni.phase1.source-tree": tree,
        "ai.moni.phase1.source-clean": "true",
    }
    if any(labels.get(key) != value for key, value in expected.items()):
        raise RuntimeError("runtime image does not match the final clean commit and source tree")
    return {
        "app_container": app_container,
        "worker_container": worker_container,
        "image_id": app_image,
        "source_commit": commit,
        "source_tree": tree,
        "source_clean": True,
    }


def check_periodic_target_picker_empty(browser: Browser) -> dict:
    browser.navigate('/platform/periodic-budget', '选择预算目标')
    browser.wait("document.body.innerText.includes('还没有可选择的预算目标') && !document.querySelector('.el-loading-mask')")
    observation = browser.page_checks('/platform/periodic-budget', '选择预算目标')
    if observation['hasError'] or observation['scrollWidth'] > observation['viewport'] or observation['bodyScrollWidth'] > observation['viewport']:
        raise RuntimeError(f'empty periodic target picker failed: {observation}')
    return {'name': '无账户时平台预算入口显示可操作的空目标选择器，而非错误或横向溢出', 'observation': observation}


def check_periodic_target_picker(browser: Browser, tenant: dict) -> dict:
    marker = 'periodic-target-filter-' + uuid.uuid4().hex[:12]
    browser.api('/api/platform/tenants', 'POST', {'name': marker, 'owner_email': marker + '@example.invalid', 'owner_password': 'periodic-filter-' + secrets.token_urlsafe(18), 'model_ids': []})
    browser.navigate('/platform/periodic-budget', '选择预算目标')
    browser.wait("[...document.querySelectorAll('[data-testid=periodic-target-picker] .target-card')].length>=2 && !document.querySelector('.el-loading-mask')")
    browser.fill('[data-testid=periodic-target-picker] input', tenant['id'])
    browser.wait(f"[...document.querySelectorAll('[data-testid=periodic-target-picker] .target-card')].length===1 && document.querySelector('[data-testid=periodic-target-picker]').innerText.includes({json.dumps(tenant['name'])})")
    picker = browser.evaluate(f"(()=>{{const root=document.querySelector('[data-testid=periodic-target-picker]');return{{rows:root.querySelectorAll('.target-card').length,containsOther:root.innerText.includes({json.dumps(marker)}),hasError:!!document.querySelector('.el-alert--error'),viewport:innerWidth,scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth}}}})()")
    if picker['rows'] != 1 or picker['containsOther'] or picker['hasError'] or picker['scrollWidth'] > picker['viewport'] or picker['bodyScrollWidth'] > picker['viewport']:
        raise RuntimeError(f'periodic target filtering or picker layout failed: {picker}')
    folder = browser.output / 'P1-UI-02'
    folder.mkdir(parents=True, exist_ok=True)
    viewport = 'mobile390' if picker['viewport'] == 390 else 'desktop'
    screenshot = folder / f'periodic-target-picker-{viewport}.png'
    browser.screenshot(screenshot)
    browser.click_visible(f'[data-target-id="{tenant["id"]}"] .target-select')
    browser.wait(f"location.pathname==='/platform/periodic-budget' && new URLSearchParams(location.search).get('tenant')==={json.dumps(tenant['id'])} && document.body.innerText.includes('客户周期预算')")
    browser.wait("!!document.querySelector('.periodic-budget-panel') && !document.querySelector('.el-alert--error')")
    observation = browser.evaluate("(()=>({path:location.pathname,query:location.search,viewport:innerWidth,scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth}))()")
    if observation['scrollWidth'] > observation['viewport'] or observation['bodyScrollWidth'] > observation['viewport']:
        raise RuntimeError(f'periodic target panel overflow: {observation}')
    return {'name': '多目标夹具验证真实搜索、可见卡片按钮 CDP 点击及同 UUID 深链，选择器本身无横向溢出', 'picker': picker, 'observation': observation, 'screenshot': str(screenshot.relative_to(browser.output))}


class Evidence:
    def __init__(self, output: pathlib.Path, commit: str, base_url: str, final: bool, runtime: dict | None = None):
        self.output = output
        self.occurrences = {}
        self.value = {"schema_version": 1, "status": "PARTIAL" if final else "PREVIEW", "completed": False, "commit": commit, "isolated": True, "base_url": base_url, "created_at": dt.datetime.now(dt.timezone.utc).isoformat(), "runtime": runtime or {}, "items": {}}

    def write(self):
        temporary = self.output / "browser-evidence.json.tmp"
        temporary.write_text(json.dumps(self.value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        temporary.replace(self.output / "browser-evidence.json")

    def complete(self, final: bool):
        self.value["status"] = "PASS" if final else "PREVIEW"
        self.value["completed"] = True
        if not final:
            for item in self.value["items"].values():
                for record in item.values():
                    record["status"] = "PREVIEW"
        self.write()

    def record(self, browser: Browser, item: str, viewport: str, width: int, checks: list[dict], final: bool):
        folder = self.output / item
        folder.mkdir(parents=True, exist_ok=True)
        occurrence = self.occurrences.get((item, viewport), 0) + 1
        self.occurrences[(item, viewport)] = occurrence
        stem = f"{viewport}-{occurrence:02d}.png"
        browser.screenshot(folder / stem)
        status = "PASS" if final else "PREVIEW"
        record = {"status": status, "width": width, "checks": [check["name"] for check in checks], "observations": checks, "evidence": str((folder / stem).relative_to(self.output))}
        previous = self.value["items"].get(item, {}).get(viewport)
        if previous:
            record["checks"] = previous["checks"] + record["checks"]
            record["observations"] = previous["observations"] + record["observations"]
            record["additional_evidence"] = [previous["evidence"], *previous.get("additional_evidence", [])]
        self.value["items"].setdefault(item, {})[viewport] = record
        (folder / f"{viewport}-{occurrence:02d}.json").write_text(json.dumps(record, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        self.write()


def check_page(browser: Browser, path: str, expected: str) -> dict:
    observation = browser.page_checks(path, expected)
    if observation["path"] != urllib.parse.urlsplit(path).path or observation["hasError"]:
        raise RuntimeError(f"page assertion failed: {path} {observation}")
    if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
        raise RuntimeError(f"horizontal page overflow: {path} {observation}")
    return {"name": f"{path}: {expected}，无页面横向溢出或错误告警", **observation}


def seed_gateway_config(browser: Browser, kind: str, existing: dict | None) -> dict:
    # Only the dedicated preview schema may receive synthetic legacy observations.
    if not re.fullmatch(r"phase1qa_[0-9]+_[0-9]+", phase1_fixture_psql_value("SELECT current_schema()")):
        raise RuntimeError("isolated gateway preview schema required")
    actor = str(uuid.UUID(browser.api("/api/me")["data"]["user"]["id"]))
    if existing:
        name = existing["name"]
        channel, version = str(uuid.UUID(existing["channel"])), str(uuid.UUID(existing["current"]))
    else:
        name = "qa-config-" + kind + "-" + uuid.uuid4().hex[:8]
        created = browser.api("/api/platform/channels", "POST", {
            "name": name, "channel_kind": kind, "base_url": "https://gateway.invalid/v1", "secret": uuid.uuid4().hex,
        })["data"]
        channel, version = str(uuid.UUID(created["id"])), str(uuid.UUID(created["channel_version_id"]))
    marker = GATEWAY_BOUNDARY_MARKER
    if kind == "new_api":
        table, column = "new_api_observations", "channels"
        rows = [{"id": "7", "name": "qa-supplier", "models": ["glm-4.7-air"], "mapping": {},
                 "status": 1, "weight": "1", "priority": "1", "key": marker}]
    elif kind == "sub2api":
        table, column = "sub2api_admin_observations", "resources"
        rows = [
            {"type": "account", "id": "7", "name": "qa-account", "fields": [
                {"name": "platform", "value": "openai"}, {"name": "status", "value": "active"},
                {"name": "oauth_status", "value": "not_readable"}, {"name": "session_status", "value": "not_readable"}], "models": []},
            {"type": "group", "id": "4", "name": "qa-group", "fields": [
                {"name": "platform", "value": "openai"}, {"name": "status", "value": "active"}], "models": ["qa-model"]},
            {"type": "proxy", "id": "9", "name": "qa-proxy", "fields": [
                {"name": "protocol", "value": "http"}, {"name": "host", "value": "proxy.invalid"},
                {"name": "port", "value": "8080"}, {"name": "status", "value": "active"}], "models": []},
        ]
    else:
        table, column = "litellm_model_observations", "deployments"
        rows = [{"id": model, "model_name": model, "litellm_model": "openai/chat",
                 "custom_llm_provider": "openai", "api_base": address, "db_model": True}
                for model, address in [
                    ("qa-legacy", f"https://supplier.invalid/{marker}?v={marker}#{marker}"),
                    ("qa-private", f"https://{marker}@private.invalid/v1"),
                    ("qa-valid", "https://valid.invalid"),
                ]]
    phase1_fixture_psql_value(f"""INSERT INTO {table}
        (id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,{column})
        VALUES ('{uuid.uuid4()}','{channel}','{version}','{actor}','qa-read','https://admin.invalid','','{json.dumps(rows)}'::jsonb);""")
    return {"channel": channel, "name": name, "kind": kind}


def gateway_config_network(origin: str, requests: list[tuple[str, str]], channel: str, endpoint: str) -> dict:
    base = urllib.parse.urlsplit(origin)
    root = f"/api/platform/channels/{channel}/"
    config_reads = connector_reads = 0
    for method, address in requests:
        try:
            url = urllib.parse.urlsplit(address)
        except ValueError:
            raise RuntimeError("invalid gateway network destination") from None
        if (method != "GET" or url.scheme not in ("http", "https") or
                (url.scheme, url.netloc) != (base.scheme, base.netloc) or
                GATEWAY_BOUNDARY_MARKER in urllib.parse.unquote(address)):
            raise RuntimeError("unexpected gateway network activity")
        config_reads += url.path == root + endpoint
        connector_reads += url.path == root + "admin-connector"
    if not config_reads or not connector_reads:
        raise RuntimeError("gateway configuration or connector read was not observed")
    # Never put captured URLs, request data or identifying query strings in evidence.
    return {"same_origin_gets": len(requests), "config_reads": config_reads,
            "connector_reads": connector_reads, "websockets": 0}


def check_gateway_dom(browser: Browser) -> None:
    # Check live form properties too. Setting input.value need not change outerHTML.
    # Only the boolean leaves the page.
    safe = browser.evaluate(f"""(() => {{
        const marker = {json.dumps(GATEWAY_BOUNDARY_MARKER)};
        return !document.querySelector('iframe,frame,object,embed') &&
          !document.documentElement.outerHTML.includes(marker) &&
          ![...document.querySelectorAll('input,textarea,select')].some(field => field.value.includes(marker));
    }})()""")
    if safe is not True:
        raise RuntimeError("gateway DOM boundary check failed")


def check_gateway_config(browser: Browser, fixture: dict) -> dict:
    kind = fixture["kind"]
    endpoint = {"new_api": "new-api", "sub2api": "sub2api", "litellm": "litellm"}[kind]
    network = []
    browser.cdp.network_requests = network
    try:
        browser.cdp.call("Network.enable")
        browser.navigate("/platform/channels", "上游渠道")
        browser.click_row_action(fixture["name"], "网关配置")
        browser.wait(f"""(() => {{
          const root = document.querySelector('[data-testid=gateway-config]');
          const caps = root?.querySelector('[data-testid=admin-connector-capabilities]');
          const overlay = root?.closest('.el-overlay');
          return caps?.innerText.includes({json.dumps(kind)}) && caps.innerText.includes('只读连接器') &&
            !overlay?.getAnimations({{subtree:true}}).some(a => a.playState === 'running') &&
            !root.querySelector('.el-loading-mask,.el-alert--error') &&
            root.querySelector('.saved')?.innerText.includes('qa-read');
        }})()""")
        check_gateway_dom(browser)
        if kind == "new_api":
            browser.wait("document.querySelector('[data-testid=new-api-channel]')?.innerText.includes('qa-supplier')")
        elif kind == "sub2api":
            browser.wait("""(() => {
              const rows = [...document.querySelectorAll('[data-testid=sub2api-resource]')];
              const text = rows.map(row => row.innerText).join('\\n');
              return rows.length === 3 && text.includes('qa-account') && text.includes('qa-group') &&
                text.includes('qa-proxy') && text.includes('OAuth/session 凭证状态') &&
                !text.includes('qa-secret') && !text.includes('must-not-leak');
            })()""")
        else:
            browser.wait("""(() => {
              const rows = [...document.querySelectorAll('[data-testid=litellm-deployment]')];
              const address = model => rows.find(row => row.querySelector('strong')?.textContent === model)
                ?.querySelector('.mono')?.textContent.trim();
              return address('qa-legacy') === 'https://supplier.invalid' &&
                address('qa-private') === '接口地址未设置' && address('qa-valid') === 'https://valid.invalid';
            })()""")
        browser.check_page_width("gateway configuration")
    finally:
        browser.cdp.call("Network.disable")
        browser.cdp.network_requests = None
    counts = gateway_config_network(browser.base_url, network, fixture["channel"], endpoint)
    check_gateway_dom(browser)
    return {"name": f"{kind} 已存快照与只读连接器均为同源读取，截图前 DOM 和表单检查通过",
            "kind": kind, "dom_checked": True, "form_values_checked": True, "embedded_frames": 0, **counts}


def record_gateway_boundaries(browser: Browser, evidence: Evidence, *, final: bool = False, new_api: dict | None = None):
    for kind, existing in (("new_api", new_api), ("sub2api", None), ("litellm", None)):
        try:
            fixture = seed_gateway_config(browser, kind, existing)
        except Exception:
            raise RuntimeError(f"{kind} gateway fixture setup failed") from None
        for viewport, width, height in VIEWPORTS:
            browser.viewport(width, height)
            observation = check_gateway_config(browser, fixture)
            evidence.record(browser, "P1-UI-02", viewport, width, [observation], final)
            browser.click_text("关闭", "[data-testid=gateway-config] .el-dialog__footer button")
            browser.wait("!document.querySelector('[data-testid=gateway-config]')")


def check_gateway_artifacts(output: pathlib.Path, app: str, worker: str) -> dict:
    marker = GATEWAY_BOUNDARY_MARKER.encode("ascii")
    counts = {"json_files": 0, "csv_files": 0, "container_logs": 0}
    for path in output.rglob("*"):
        suffix = path.suffix.lower()
        if suffix not in (".json", ".csv") or not path.is_file():
            continue
        if marker in path.read_bytes():
            raise RuntimeError("gateway boundary check failed in exported evidence")
        counts[suffix[1:] + "_files"] += 1
    if not counts["json_files"] or not counts["csv_files"]:
        raise RuntimeError("gateway export evidence missing")
    for container in (app, worker):
        # Docker forwards container stderr separately. Never forward either
        # stream to the console or copy it into the evidence directory.
        result = subprocess.run(["docker", "logs", container], capture_output=True, timeout=30)
        if result.returncode:
            raise RuntimeError("gateway log evidence unavailable")
        if marker in result.stdout or marker in result.stderr:
            raise RuntimeError("gateway boundary check failed in container logs")
        counts["container_logs"] += 1
    return {"status": "PASS", **counts}


def check_gateway_request_impact(browser: Browser) -> dict:
    observation = check_page(browser, "/platform/gateway-monitor", "本地完整写出率")
    root = "document.querySelector('[data-testid=gateway-impact]')"
    total = "Number(document.querySelector('[data-testid=gateway-impact-total]')?.innerText.replaceAll(',', ''))"
    browser.wait(f"{root}?.dataset.window === '24h' && {total} > 0")
    entry_count = browser.evaluate(total)
    browser.click_visible('[data-testid="gateway-impact-15m"]')
    browser.wait(f"{root}?.dataset.window === '15m'")
    browser.click_visible('[data-testid="gateway-impact-24h"]')
    browser.wait(f"{root}?.dataset.window === '24h' && {total} === {entry_count}")
    before = browser.evaluate(f"{root}.dataset.observedAt")
    browser.click_visible('[data-testid="gateway-impact-refresh"]')
    browser.wait(f"{root}?.dataset.observedAt !== {json.dumps(before)} && {total} === {entry_count}")
    browser.click_visible('[data-testid="gateway-impact"] .plot button:last-child')
    browser.wait(f"{root}.querySelector('.plot button:last-child').getAttribute('aria-pressed') === 'true'")
    browser.click_text("全部时段", ".selection button")
    browser.wait(f"!{root}.querySelector('.plot button[aria-pressed=true]')")
    browser.evaluate("window.scrollTo(0, 0)")
    return {**observation, "name": "网关监控显示实际入口，切换窗口、刷新与趋势选择不增加请求", "entry_count": entry_count}


def validate_alert_quality_units(labels: list[str]) -> None:
    if labels != ["触发阈值（万分比）", "恢复阈值（万分比）"]:
        raise RuntimeError("quality alert rate fields must visibly label both thresholds in basis points")


def validate_alert_quality_reads(origin: str, requests: list[tuple[str, str]], target: dict[str, str]) -> int:
    same_origin = urllib.parse.urlsplit(origin)[:2]
    expected = {key: [value] for key, value in target.items()}
    reads = 0
    for method, address in requests:
        url = urllib.parse.urlsplit(address)
        if method != "GET" or url[:2] != same_origin:
            raise RuntimeError("alert drill emitted an external or write request")
        if url.path == "/api/platform/gateway-monitor/upstream":
            if urllib.parse.parse_qs(url.query, keep_blank_values=True) != expected:
                raise RuntimeError("alert drill emitted an unscoped or mismatched quality request")
            reads += 1
    if not reads:
        raise RuntimeError("alert drill did not read upstream quality")
    return reads


def check_alert_quality_return(browser: Browser, version: str, model: str, screenshot: pathlib.Path) -> dict:
    # Only one non-retired rule per (kind, scope_id). The second viewport reuses
    # the first viewport's disabled fixture without triggering an evaluation.
    label = f"qa-quality-{version[:8]}"
    browser.wait("""(() => {
        const dialog = document.querySelector('.alert-writer');
        return dialog?.querySelector('input[aria-label="告警规则名称"]:enabled') &&
            !dialog.closest('.el-overlay')?.getAnimations({subtree:true}).some(a => a.playState === 'running') &&
            document.querySelector('.alerts-page [data-rules-loaded=true]') && !document.querySelector('.el-loading-mask');
    })()""")
    validate_alert_quality_units(browser.evaluate("""['质量告警触发阈值', '质量告警恢复阈值'].map(name => {
        const input = document.querySelector('.alert-writer input[aria-label="' + name + '"]');
        const label = input?.closest('.el-form-item')?.querySelector('.el-form-item__label');
        if (!label?.checkVisibility({visibilityProperty:true, opacityProperty:true})) return '';
        label.scrollIntoView({block:'center'});
        const rect = label.getBoundingClientRect();
        return rect.top >= 0 && rect.bottom <= innerHeight && rect.left >= 0 && rect.right <= innerWidth
            ? label.innerText.trim() : '';
    })"""))
    row = f"[...document.querySelectorAll('.alerts-page .el-table__row')].find(r=>r.querySelector('strong')?.innerText === {json.dumps(label)})"
    if not browser.evaluate(f"!!{row}"):
        browser.fill('input[aria-label="告警规则名称"]', label)
        browser.fill('input[aria-label="质量告警触发阈值"]', '9500')
        browser.fill('input[aria-label="质量告警恢复阈值"]', '9800')
        browser.select_form_item("观察窗口（秒）", "10 分钟")
        browser.click_text("创建规则", ".alert-writer button")
        browser.wait("!!document.querySelector('.alert-writer .receipt-id') && !!document.querySelector('.alert-writer .el-alert--success')")
    browser.evaluate("document.querySelector('.el-dialog .el-dialog__headerbtn')?.click()")
    browser.wait(f"!document.querySelector('.el-dialog') && !document.querySelector('.el-loading-mask') && {row}?.innerText.includes('停用')")

    # Capture both navigations separately. A correct second request must not hide
    # an initial unfiltered read, and a reload must not reuse the previous DOM.
    target = {"version_id": version, "model": model, "window": "10m"}
    network = []
    browser.cdp.network_requests = network
    try:
        browser.cdp.call("Network.enable")
        browser.click_row_action(label, "详情")
        browser.wait("!!document.querySelector('[data-testid=alert-open-quality]:enabled')")
        browser.click_visible('[data-testid="alert-open-quality"]')
        reads = {}
        for stage in ("opened", "reloaded"):
            if stage == "reloaded":
                prior = browser.evaluate("performance.timeOrigin")
                browser.cdp.call("Page.reload")
                browser.wait(f"performance.timeOrigin !== {json.dumps(prior)}")
            browser.check_browser_path("/platform/gateway-monitor", target)
            browser.wait("!!document.querySelector('[data-testid=upstream-quality]')")
            view = browser.evaluate("""(() => {
                const root = document.querySelector('[data-testid=upstream-quality]');
                const {version, model, window, from, to} = root.dataset;
                return {version_id: version, model, window, seconds: (Date.parse(to) - Date.parse(from)) / 1000,
                        empty: root.querySelector('[data-testid=quality-attempts]')?.innerText.trim() === '0' &&
                            !!root.querySelector('.el-empty'),
                        versions: [...root.querySelectorAll('[data-testid=quality-channel]')].map(row => row.dataset.version)};
            })()""")
            # A fixture can age out of the moving window. Only a proven zero
            # with the empty view may replace a row for the exact version.
            version_matches = view["versions"] == [version] or (not view["versions"] and view["empty"])
            if any(view.get(k) != v for k, v in target.items()) or view["seconds"] != 600 or not version_matches:
                raise RuntimeError(f"alert quality view lost the rule version, model or time range on {stage}")
            browser.check_page_width("alert quality drill")
            if stage == "opened":
                reads[stage] = validate_alert_quality_reads(browser.base_url, network, target)
                network.clear()
        browser.screenshot(screenshot)
    finally:
        browser.cdp.call("Network.disable")
        browser.cdp.network_requests = None
    reads["reloaded"] = validate_alert_quality_reads(browser.base_url, network, target)
    return {**target, "same_origin_quality_gets": reads, "screenshot": str(screenshot.relative_to(browser.output))}


def check_upstream_quality(browser: Browser, fixture: dict, screenshot: pathlib.Path) -> dict:
    root = "document.querySelector('[data-testid=upstream-quality]')"
    model = fixture["upstream_model"]
    version = fixture["version_id"]
    browser.click_visible('[data-testid="quality-tab"]')
    browser.wait(f"{root}?.dataset.window === '24h' && !!document.querySelector('[data-testid=quality-channel]')")
    browser.check_page_width("upstream channel quality")
    browser.screenshot(screenshot)
    bounds = browser.evaluate(f"({{from:{root}.dataset.from,to:{root}.dataset.to}})")
    browser.click_visible('[data-testid="quality-models"]')
    model_selector = f'[data-testid="quality-model"][data-model={json.dumps(model)}] [data-testid="quality-pick-model"]'
    browser.wait(f"!!document.querySelector({json.dumps(model_selector)})")
    browser.check_page_width("upstream model quality")
    browser.click_visible(model_selector)
    browser.wait(f"{root}?.dataset.model === {json.dumps(model)} && {root}.dataset.to === {json.dumps(bounds['to'])}")
    failed = f'[data-version="{version}"] [data-testid="quality-drill-failed"]:enabled'
    browser.wait(f"!!document.querySelector({json.dumps(failed)})")
    browser.cdp.call("Network.enable")
    browser.cdp.network_requests = []
    try:
        browser.click_visible(failed)
        wait_channel_request_history_version(browser, version)
        wait_channel_request_history_row(browser, fixture, {"协议结果": "失败", "供应商用量": "用量缺失"})
    finally:
        browser.cdp.call("Network.disable")
        requests = browser.cdp.network_requests or []
        browser.cdp.network_requests = None
    history = []
    for method, url in requests:
        parsed = urllib.parse.urlsplit(url)
        if method != "GET" or (parsed.scheme, parsed.netloc) != urllib.parse.urlsplit(browser.base_url)[:2]:
            raise RuntimeError("quality drill emitted an external or write request")
        if parsed.path == f"/api/platform/channels/{fixture['channel_id']}/request-attempts":
            history.append(urllib.parse.parse_qs(parsed.query))
    if len(history) != 1 or any(history[0].get(key) != [value] for key, value in
                                {"version_id": version, "model": model, "status": "quality_failed"}.items()):
        raise RuntimeError("quality drill lost the selected version, model or failure filter")
    def utc_instant(value: str):
        return dt.datetime.strptime(value, "%Y-%m-%dT%H:%M:%S.%fZ" if "." in value else "%Y-%m-%dT%H:%M:%SZ")

    for key in ("from", "to"):
        if utc_instant(history[0][key][0]) != utc_instant(bounds[key]):
            raise RuntimeError("quality drill changed the time range")
    link = browser.evaluate(f"document.querySelector({json.dumps(channel_request_history_link(fixture))}).getAttribute('href')")
    if urllib.parse.parse_qs(urllib.parse.urlsplit(link).query) != {"request_id": [fixture["request_id"]], "tenant_id": [fixture["tenant_id"]], "source": ["text"]}:
        raise RuntimeError("quality drill has an incorrect lookup link")
    browser.click_text("关闭", f"{CHANNEL_REQUEST_HISTORY} .el-dialog__footer button")
    browser.wait(f"!document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)})")
    browser.click_visible(f'[data-version="{version}"] [data-testid="quality-alert-rule"]')
    browser.wait("document.querySelector('[data-testid=alert-rule-kind]') !== null")
    preset = browser.evaluate("""(()=>{const scope=document.querySelector('input[aria-label="告警目标资源 UUID"]');
      const model=document.querySelector('input[aria-label="告警上游模型"]');
      return {scope:scope?.value,model:model?.value,kind:document.querySelector('[data-testid=alert-rule-kind]')?.innerText}})()""")
    if preset.get("scope") != version or preset.get("model") != model:
        raise RuntimeError(f"alert preset lost version or model: {preset}")
    alert_return = check_alert_quality_return(browser, version, model, screenshot.with_name(screenshot.stem + "-alert.png"))
    return {"name": "模型成功率进入渠道版本排行，失败下钻定位原尝试和查单，告警规则返回上游质量并在刷新后保留版本、模型与窗口",
            "attempt_id": fixture["attempt_id"], "screenshot": str(screenshot.relative_to(browser.output)),
            "alert_preset": preset, "alert_return": alert_return}


def record_mock_release_evidence(browser: Browser, commit: str) -> dict:
    channels = browser.api("/api/platform/channels")["data"]
    models = browser.api("/api/platform/models")["data"]
    by_id = {row["id"]: row for row in channels}
    for model in models:
        for binding in model.get("bindings", []):
            channel = by_id.get(binding["channel_id"])
            if not channel or channel.get("channel_kind") != "direct":
                continue
            pool = browser.api("/api/platform/channels/" + channel["id"] + "/credential-pool")["data"]
            evidence_ref = "evidence/phase1-browser/" + uuid.uuid4().hex
            body = {"channel_id": channel["id"], "channel_version_id": channel["current_version"], "model_id": model["id"], "profile_version": model["profile_version"], "upstream_model": binding["upstream_model"], "variant_key": "default", "supplier": "phase1-deterministic-mock", "protocol": model["protocol"], "qualification": "mock_verified", "observed_at": time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime()) + ".000000Z", "evidence_commit": commit, "evidence_ref": evidence_ref, "evidence_sha256": hashlib.sha256(evidence_ref.encode()).hexdigest(), "source_mode": "reference_only", "source_repository": "https://github.com/QuantumNous/new-api", "source_commit": "e449cc700eb569cdfc2199cb73e97de46944f43c", "license_ref": "third_party/new-api/LICENSE", "notice_ref": "third_party/new-api/NOTICE", "modification_ref": "third_party/new-api/SOURCE.md", "boundary_ref": "evidence/mock-boundary", "usage_ref": "evidence/mock-usage", "retry_ref": "evidence/mock-retry", "cost_ref": "evidence/mock-cost", "cost_status": "known", "open_issue_codes": [], "credential_ids": [member["credential_id"] for member in pool["members"]]}
            recorded = browser.api("/api/platform/release-evidence", "POST", body)["data"]
            return {"id": recorded["id"], "channel": channel["name"], "model": model["public_name"], "evidence_ref": evidence_ref, "commit": commit}
    raise RuntimeError("no direct model binding is available for release-evidence browser coverage")


def check_release_dialog(browser: Browser, path: str, row_text: str, fixture: dict) -> dict:
    browser.navigate(path)
    browser.click_row_action(row_text, "资格证据")
    browser.wait("!!document.querySelector('[data-testid=release-evidence-list]')")
    browser.wait("(()=>{const root=document.querySelector('[data-testid=release-evidence-list]');return !!root&&[...root.querySelectorAll('button')].some(x=>x.innerText.trim().includes('详情')&&!x.disabled&&x.getClientRects().length)})()")
    browser.click_text("详情", "[data-testid=release-evidence-list] button")
    browser.wait(f"document.body.innerText.includes({json.dumps(fixture['evidence_ref'])})")
    browser.wait("(()=>{const dialog=document.querySelector('[data-testid=release-evidence-dialog]');const overlay=dialog&&dialog.closest('.el-overlay');return !!overlay&&getComputedStyle(overlay).opacity==='1'})()")
    observation = browser.evaluate("(()=>({text:document.body.innerText,scrollWidth:document.documentElement.scrollWidth,bodyScrollWidth:document.body.scrollWidth,viewport:innerWidth}))()")
    required = ["Mock 已验证（非供应商资格）", fixture["commit"], fixture["evidence_ref"], "只读证据登记"]
    if any(value not in observation["text"] for value in required):
        raise RuntimeError(f"release-evidence DOM is incomplete: {observation}")
    for canary in ["phase1-a-secret", "phase1-b-secret", "secret_ciphertext", "base_url", "allowed_cidrs"]:
        if canary in observation["text"]:
            raise RuntimeError(f"release-evidence leaked {canary}")
    if observation["scrollWidth"] > observation["viewport"] or observation["bodyScrollWidth"] > observation["viewport"]:
        raise RuntimeError(f"release-evidence horizontal overflow: {observation}")
    return {"name": f"{path}: 只读 mock 证据、精确提交/引用、无秘密或横向溢出", "observation": observation}


def close_release_dialog(browser: Browser):
    browser.click_text("关闭", "[data-testid=release-evidence-dialog] button")
    browser.wait("!document.querySelector('[data-testid=release-evidence-dialog]')")


def close_gateway_probe_history(browser: Browser):
    browser.click_text("关闭", f"{GATEWAY_PROBE_HISTORY} .history-footer button")
    browser.wait(f"!document.querySelector({json.dumps(GATEWAY_PROBE_HISTORY)})")


def wait_gateway_probe_history(browser: Browser, version: str, expected: list[tuple[str, list[str]]]):
    try:
        browser.wait(f"""(()=>{{
          const dialog=document.querySelector({json.dumps(GATEWAY_PROBE_HISTORY)});
          if(!dialog || dialog.querySelector('.el-loading-mask, .el-alert--error')) return false;
          const rows=[...dialog.querySelectorAll('[data-testid="gateway-probe-history-row"]')];
          const expected={json.dumps(expected)};
          function rowMatches(row, status, cells) {{
            const text=row.innerText;
            const cost=[...row.querySelectorAll('dt')].find(term=>term.innerText === '采购成本');
            return row.querySelector('.el-tag')?.innerText.trim() === status &&
              cost?.nextElementSibling?.innerText.trim() === '待核对' && cells.every(cell=>text.includes(cell)) &&
              (status !== '待核对' || ['完成时间','耗时','错误代码'].every(term=>!text.includes(term)));
          }}
          return dialog.querySelector('.history-id')?.innerText.trim() === {json.dumps(version)} &&
            rows.length === expected.length && expected.every(([status,cells])=>rows.some(row=>rowMatches(row,status,cells)));
        }})()""")
    except RuntimeError as exc:
        raise RuntimeError(f"trial history did not render the expected records for channel version {version}") from exc


def select_history_version(browser: Browser, dialog: str, version: str):
    browser.click_visible(f"{dialog} .el-select__wrapper")
    option = f'.el-select-dropdown__item[title="{version}"]'
    browser.wait(f"""(()=>{{
      const option = document.querySelector({json.dumps(option)});
      if (!option) return false;
      const bounds = option.getBoundingClientRect();
      if (bounds.width <= 0 || bounds.height <= 0) return false;
      const hit = document.elementFromPoint(bounds.left + bounds.width / 2, bounds.top + bounds.height / 2);
      return hit === option || option.contains(hit);
    }})()""")
    browser.click_visible(option)


def check_gateway_probe_history(browser: Browser, fixture: dict, mock_container: str) -> dict:
    def persisted_counts():
        return phase1_fixture_psql_value("SELECT (SELECT count(*) FROM gateway_onboarding_probes), (SELECT count(*) FROM gateway_onboarding_probe_results)")

    def receipt_count():
        raw = docker_output("exec", mock_container, "wget", "-q", "-O", "-", "http://127.0.0.1:8090/__mock/receipts")
        return len(json.loads(raw))

    browser.navigate("/platform/channels", "上游渠道")
    browser.wait(f"document.body.innerText.includes({json.dumps(fixture['name'])})")
    before_intents, before_receipts = persisted_counts(), receipt_count()
    if not before_receipts:
        raise RuntimeError("the existing Playground fixture did not produce mock receipts before trial history readback")
    current_rows = [
        ("待核对", [fixture["pending"], "chat", "用量待确认"]),
        ("未通过", [fixture["failed"], "deepseek-chat", "已收到终态", "用量缺失", "18 ms", "gateway_onboarding_usage_unconfirmed"]),
    ]
    old_rows = [("已通过", [fixture["passed"], "glm-4.7-air", "已收到终态", "最终量已确认", "24 ms"])]
    browser.cdp.call("Network.enable")
    browser.cdp.network_requests = []
    try:
        browser.click_row_action(fixture["name"], "试调历史")
        wait_gateway_probe_history(browser, fixture["current"], current_rows)
        select_history_version(browser, GATEWAY_PROBE_HISTORY, fixture["old"])
        wait_gateway_probe_history(browser, fixture["old"], old_rows)
        browser.click_text("刷新试调历史", f"{GATEWAY_PROBE_HISTORY} .history-footer button")
        wait_gateway_probe_history(browser, fixture["old"], old_rows)
        select_history_version(browser, GATEWAY_PROBE_HISTORY, fixture["current"])
        wait_gateway_probe_history(browser, fixture["current"], current_rows)
        browser.click_text("刷新试调历史", f"{GATEWAY_PROBE_HISTORY} .history-footer button")
        wait_gateway_probe_history(browser, fixture["current"], current_rows)
        close_gateway_probe_history(browser)
        prior_document = browser.evaluate("performance.timeOrigin")
        browser.cdp.call("Page.reload")
        browser.wait(f"performance.timeOrigin !== {json.dumps(prior_document)}")
        browser.click_row_action(fixture["name"], "试调历史")
        wait_gateway_probe_history(browser, fixture["current"], current_rows)
    finally:
        browser.cdp.call("Network.disable")
    network = browser.cdp.network_requests
    browser.cdp.network_requests = None
    if network is None:
        raise RuntimeError("browser trial history network observation was unavailable")

    root = f"/api/platform/channels/{fixture['channel']}"
    versions_path, probes_path = root + "/onboarding-probe-versions", root + "/onboarding-probes"
    origin = urllib.parse.urlsplit(browser.base_url)
    versions_count, read_versions = 0, []
    for method, request_url in network:
        url = urllib.parse.urlsplit(request_url)
        if url.scheme in ("http", "https") and (method != "GET" or (url.scheme, url.netloc) != (origin.scheme, origin.netloc)):
            raise RuntimeError("trial history emitted a write or an external browser request")
        if url.path == versions_path and not url.query:
            versions_count += 1
        elif url.path == probes_path:
            query = urllib.parse.parse_qs(url.query)
            if set(query) != {"version_id"} or len(query["version_id"]) != 1:
                raise RuntimeError("trial history did not read exactly the selected version")
            read_versions.append(query["version_id"][0])
        elif url.path.startswith(root + "/"):
            raise RuntimeError("trial history accessed another channel operation")
    expected_versions = [fixture["current"], fixture["old"], fixture["old"], fixture["current"], fixture["current"], fixture["current"]]
    if versions_count < 2 or read_versions != expected_versions:
        raise RuntimeError("trial history did not read the displayed version after selection, refresh, or reopen")

    after_intents, after_receipts = persisted_counts(), receipt_count()
    if before_intents != after_intents or before_receipts != after_receipts:
        raise RuntimeError("viewing trial history changed persisted probes or dispatched to the mocked upstream")
    browser.check_page_width("gateway trial history")
    intents, results = map(int, after_intents.split("|"))
    return {"name": "上游网关试调历史默认当前版本，切换与刷新读取原记录，重载页面后重新打开仍可见待核对；浏览期间只读且上游未派发",
            "channel_id": fixture["channel"], "current_version_id": fixture["current"], "old_version_id": fixture["old"],
            "pending_probe_id": fixture["pending"], "passed_probe_id": fixture["passed"], "failed_probe_id": fixture["failed"],
            "version_list_gets": versions_count, "probe_list_gets": len(read_versions), "intent_count": intents,
            "terminal_count": results, "upstream_receipts_before": before_receipts, "upstream_receipts_after": after_receipts}


def check_channel_version_impact(browser: Browser, fixture: dict, *, republished: bool) -> dict:
    def wait_comparison(previous: str, labels: list[str]):
        browser.wait(f"""(()=>{{
          const root=document.querySelector({json.dumps(CHANNEL_IMPACT)});
          if (!root || root.querySelector('.el-loading-mask,.el-alert--error')) return false;
          return root.querySelector('[data-side=previous] .version-id')?.innerText.trim()==={json.dumps(previous)} &&
            root.querySelector('[data-side=current] .version-id')?.innerText.trim()==={json.dumps(fixture['current'])} &&
            {json.dumps(labels)}.every(label=>root.innerText.includes(label));
        }})()""")
        browser.check_page_width("channel version impact")
        if browser.evaluate(f"document.querySelector('{CHANNEL_IMPACT} .impact-body').scrollWidth > document.querySelector('{CHANNEL_IMPACT} .impact-body').clientWidth + 1"):
            raise RuntimeError("horizontal overflow in channel comparison")

    browser.navigate("/platform/channels", "上游渠道")
    browser.wait(f"document.body.innerText.includes({json.dumps(fixture['name'])})")
    browser.cdp.call("Network.enable")
    browser.cdp.network_requests = []
    try:
        browser.click_row_action(fixture["name"], "版本对比")
        if republished:
            wait_comparison(fixture["middle"], ["全部 1 条已发布绑定均使用当前版本"])
            if browser.evaluate(f"!!document.querySelector('{CHANNEL_IMPACT} article')"):
                raise RuntimeError("obsolete binding still visible after republishing")
        else:
            wait_comparison(fixture["middle"], ["接口路径", "global", "cn", fixture["model_name"], "glm-4.7-air", "路由 r1", fixture["old"]])
            browser.click_text("对比此版", f"{CHANNEL_IMPACT} article button")
            wait_comparison(fixture["old"], ["已轮换", "对比中", fixture["model_name"]])
            for side, version, probe in (("previous", fixture["old"], fixture["passed"]), ("current", fixture["current"], fixture["pending"])):
                buttons = f"{CHANNEL_IMPACT} [data-side={side}] button"
                browser.click_text("调用记录", buttons)
                wait_channel_request_history_version(browser, version)
                browser.click_text("关闭", f"{CHANNEL_REQUEST_HISTORY} .el-dialog__footer button")
                browser.wait(f"!document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)})")
                browser.click_text("试调历史", buttons)
                browser.wait(f"""(()=>{{
                  const root=document.querySelector({json.dumps(GATEWAY_PROBE_HISTORY)});
                  return root?.querySelector('.history-id')?.innerText.trim()==={json.dumps(version)} &&
                    root.innerText.includes({json.dumps(probe)}) && !root.querySelector('.el-loading-mask');
                }})()""")
                close_gateway_probe_history(browser)
    finally:
        browser.cdp.call("Network.disable")
        network = browser.cdp.network_requests or []
        browser.cdp.network_requests = None
    origin = urllib.parse.urlsplit(browser.base_url)
    reads = {"request-attempts": [], "onboarding-probes": []}
    root = f"/api/platform/channels/{fixture['channel']}/"
    for method, url in network:
        parsed = urllib.parse.urlsplit(url)
        if method != "GET" or parsed[:2] != origin[:2]:
            raise RuntimeError("channel comparison emitted a write or external request")
        endpoint = parsed.path.removeprefix(root)
        if endpoint in reads:
            reads[endpoint].append(urllib.parse.parse_qs(parsed.query).get("version_id", [None])[0])
    expected = [] if republished else [fixture["old"], fixture["current"]]
    if any(versions != expected for versions in reads.values()):
        raise RuntimeError("channel comparison opened the wrong history version")
    return {"name": "重新发布后旧版绑定清零" if republished else "New API 变更地址、地域与凭据后定位旧路由，按两侧版本只读查看调用与试调",
            "history_reads": reads, "channel_id": fixture["channel"], "current": fixture["current"], "previous": fixture["middle"], "original": fixture["old"]}


def channel_request_history_fixture(browser: Browser, request_id: str, *, choose_last: bool = True) -> dict:
    lookup = browser.api(f"/api/platform/requests/{request_id}")["data"]
    attempt = lookup["attempts"][-1 if choose_last else 0]
    return {"request_id": request_id, "tenant_id": lookup["tenant_id"], "channel_id": attempt["channel_id"],
            "channel_name": attempt["channel_name"], "version_id": attempt["channel_version_id"],
            "kind": attempt["channel_kind"], "attempt_id": attempt["id"], "upstream_model": attempt["upstream_model"],
            "protocol_outcome": attempt["protocol_outcome"], "usage": (attempt["usage"] or {}).get("status"),
            "cost_basis": attempt["cost"]["status"], "billing_status": lookup["billing_status"]}


def open_channel_request_history(browser: Browser, fixture: dict):
    browser.navigate("/platform/channels", "上游渠道")
    browser.click_row_action(fixture["channel_name"], "调用记录")
    browser.wait(f"!!document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)})")


def channel_request_history_link(fixture: dict) -> str:
    return f'{CHANNEL_REQUEST_HISTORY} {CHANNEL_REQUEST_HISTORY_ROW} a[href^="/platform/reports?"][href*="request_id={fixture["request_id"]}"]'


def wait_channel_request_history_version(browser: Browser, version: str):
    browser.wait(f"""(()=>{{
      const root=document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)});
      return root?.querySelector('.history-id')?.innerText.trim() === {json.dumps(version)} &&
        !!root.querySelector('.history-records') && !root.querySelector('.el-loading-mask,.el-alert--error');
    }})()""")


def wait_channel_request_history_row(browser: Browser, fixture: dict, fields: dict[str, str]):
    selector = channel_request_history_link(fixture)
    browser.wait(f"""(()=>{{
      const link=document.querySelector({json.dumps(selector)});
      const row=link?.closest({json.dumps(CHANNEL_REQUEST_HISTORY_ROW)});
      const records=row?.closest('.history-records');
      if(!records || records.querySelector('.el-loading-mask') ||
         link.innerText.trim() !== {json.dumps(fixture['request_id'])}) return false;
      const values=Object.fromEntries([...row.querySelectorAll('dt')].map(term=>[term.innerText,term.nextElementSibling.innerText.trim()]));
      return Object.entries({json.dumps({'尝试 ID': fixture['attempt_id'], '上游模型': fixture['upstream_model'], **fields})})
        .every(([name,value])=>values[name] === value);
    }})()""")
    browser.check_page_width("channel request history")


def follow_channel_request_history_link(browser: Browser, fixture: dict, labels: list[str]):
    browser.click_visible(channel_request_history_link(fixture))
    browser.check_browser_path("/platform/reports", {"request_id": fixture["request_id"], "tenant_id": fixture["tenant_id"], "source": "text"})
    browser.wait(f"""(()=>{{
      const result=document.querySelector({json.dumps(REQUEST_LOOKUP_RESULT)});
      return result && {json.dumps([fixture['request_id'], fixture['attempt_id'], *labels])}.every(label=>result.innerText.includes(label));
    }})()""")
    browser.check_page_width("channel request history linked request")


def check_channel_request_history_success(browser: Browser, fixture: dict, current_version: str, screenshot: pathlib.Path | None = None) -> dict:
    if (fixture["protocol_outcome"], fixture["usage"], fixture["billing_status"]) != ("completed", "confirmed_final", "settled"):
        raise RuntimeError("channel success fixture did not settle with confirmed supplier usage")
    open_channel_request_history(browser, fixture)
    wait_channel_request_history_version(browser, current_version)
    old_version = current_version != fixture["version_id"]
    if old_version:
        browser.wait(f"document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)})?.innerText.includes('此范围暂无调用记录') && !document.querySelector({json.dumps(channel_request_history_link(fixture))})")
        select_history_version(browser, CHANNEL_REQUEST_HISTORY, fixture["version_id"])
        wait_channel_request_history_version(browser, fixture["version_id"])
    wait_channel_request_history_row(browser, fixture, {"协议结果": "已完成", "供应商用量": "最终量已确认", "收费状态": "已结算"})
    if screenshot:
        browser.evaluate(f"document.querySelector({json.dumps(channel_request_history_link(fixture))}).scrollIntoView({{block:'center'}})")
        browser.screenshot(screenshot)
    detail_labels = ["已结算", "最终量已确认", "New API · 外部转发" if fixture["kind"] == "new_api" else "直连供应商"]
    follow_channel_request_history_link(browser, fixture, detail_labels)
    observation = {"name": "渠道调用记录按版本读取已结算尝试，完整请求 ID 链接返回原尝试", "current_version_id": current_version,
                   "selected_old_version": old_version, **fixture}
    if screenshot:
        observation["screenshot"] = str(screenshot.relative_to(browser.output))
    return observation


def check_channel_request_history_failure(browser: Browser, fixture: dict) -> dict:
    if (fixture["protocol_outcome"], fixture["usage"], fixture["cost_basis"], fixture["billing_status"]) != ("failed", "missing", "unknown", "pending_reconciliation"):
        raise RuntimeError("interrupted channel fixture lost its failed protocol and pending financial evidence")
    open_channel_request_history(browser, fixture)
    wait_channel_request_history_version(browser, fixture["version_id"])
    fields = {"协议结果": "失败", "供应商用量": "用量缺失", "采购成本": "待核对", "收费状态": "待核对"}
    wait_channel_request_history_row(browser, fixture, fields)
    model = fixture["upstream_model"]
    browser.cdp.call("Network.enable")
    browser.cdp.network_requests = []
    try:
        for status in ("失败", "待核对"):
            browser.click_visible(f"{CHANNEL_REQUEST_HISTORY} .history-filters .el-select__wrapper")
            browser.wait(f"[...document.querySelectorAll('.el-select-dropdown__item')].some(option=>option.innerText.trim() === {json.dumps(status)} && option.getClientRects().length)")
            browser.click_text(status, ".el-select-dropdown__item")
            wait_channel_request_history_version(browser, fixture["version_id"])
            wait_channel_request_history_row(browser, fixture, fields)
        model_input = f'{CHANNEL_REQUEST_HISTORY} input[aria-label="上游模型"]'
        browser.fill(model_input, model + "-no-exact-match")
        browser.click_text("查询调用记录", f"{CHANNEL_REQUEST_HISTORY} button")
        browser.wait(f"document.querySelector({json.dumps(CHANNEL_REQUEST_HISTORY)})?.innerText.includes('此范围暂无调用记录')")
        browser.fill(model_input, model)
        browser.click_text("查询调用记录", f"{CHANNEL_REQUEST_HISTORY} button")
        wait_channel_request_history_row(browser, fixture, fields)
    finally:
        browser.cdp.call("Network.disable")
        network = browser.cdp.network_requests or []
        browser.cdp.network_requests = None
    endpoint = f"/api/platform/channels/{fixture['channel_id']}/request-attempts"
    filters = []
    for method, url in network:
        parsed = urllib.parse.urlsplit(url)
        if method != "GET" or (parsed.scheme, parsed.netloc) != urllib.parse.urlsplit(browser.base_url)[:2]:
            raise RuntimeError("channel history filters emitted a write or an external request")
        if parsed.path == endpoint:
            args = urllib.parse.parse_qs(parsed.query)
            filters.append((args.get("version_id", [None])[0], args.get("status", [None])[0], args.get("model", [None])[0]))
    expected = [(fixture["version_id"], status, upstream) for status, upstream in
                (("failed", None), ("pending", None), ("pending", model + "-no-exact-match"), ("pending", model))]
    if filters != expected:
        raise RuntimeError(f"channel history did not send the selected filters: {filters}")
    follow_channel_request_history_link(browser, fixture, ["用量缺失", "待核对"])
    return {"name": "断流缺用量尝试同时命中失败与待核对筛选，精确模型和请求链接可用", "filtered_gets": len(filters), **fixture}


def current_nav_visible(browser: Browser):
    browser.wait("(()=>{const nav=document.querySelector('.sidebar-nav'),current=document.querySelector('.sidebar .nav-link.selected');if(!nav||!current)return false;const n=nav.getBoundingClientRect(),c=current.getBoundingClientRect();return c.top>=n.top-1&&c.bottom<=n.bottom+1})()")


def check_platform_navigation(browser: Browser) -> list[dict]:
    mobile = browser.evaluate("innerWidth <= 800")
    if mobile:
        browser.evaluate("document.querySelector('.mobile-menu').click()")
        browser.wait("document.querySelector('.sidebar').classList.contains('is-mobile-open') && !document.querySelector('.sidebar').inert")
    browser.navigate('/platform/reports', '运营与成本报表')
    current_nav_visible(browser)
    report = browser.evaluate("(()=>{const selected=document.querySelector('.sidebar .nav-link.selected');return{groups:[...document.querySelectorAll('.nav-group')].map(g=>({title:g.querySelector('.nav-group-title').innerText,expanded:g.querySelector('.nav-group-title').getAttribute('aria-expanded')==='true'})),selectedPath:selected&&selected.getAttribute('href'),selectedGroup:selected&&selected.closest('.nav-group-links').id}})()")
    if [g['title'] for g in report['groups']] != ['客户与权限','渠道与定价','资金与结算','运营与审计'] or report['selectedPath'] != '/platform/reports' or report['selectedGroup'] != 'platform-group-operations':
        raise RuntimeError(f'platform navigation grouping/current route failed: {report}')
    if not next(g['expanded'] for g in report['groups'] if g['title']=='运营与审计'):
        raise RuntimeError('current platform group did not expand')
    browser.navigate('/platform/periodic-budget', '周期预算')
    current_nav_visible(browser)
    periodic = browser.evaluate("(()=>{const selected=document.querySelector('.sidebar .nav-link.selected');return{selectedPath:selected&&selected.getAttribute('href'),selectedGroup:selected&&selected.closest('.nav-group-links').id,title:document.querySelector('.breadcrumbs').innerText}})()")
    if periodic['selectedPath'] != '/platform/periodic-budget' or periodic['selectedGroup'] != 'platform-group-funds':
        raise RuntimeError(f'periodic budget lost navigation context: {periodic}')
    browser.navigate('/platform/procurement', '采购账户与对账')
    browser.evaluate("document.querySelector('.sidebar-nav').scrollTop=0")
    browser.navigate('/platform/periodic-budget', '周期预算')
    current_nav_visible(browser)
    before_toggle = browser.evaluate("document.querySelector('.nav-group-title[aria-controls=\"platform-group-channels\"]').getAttribute('aria-expanded')==='true'")
    browser.click_text('渠道与定价', '.nav-group-title')
    expected_toggle = 'false' if before_toggle else 'true'
    browser.wait(f"document.querySelector('.nav-group-title[aria-controls=\"platform-group-channels\"]').getAttribute('aria-expanded')==='{expected_toggle}'")
    stored = browser.evaluate("sessionStorage.getItem('moni:platform-navigation:v1')")
    if not stored or json.loads(stored).get('channels') != (not before_toggle):
        raise RuntimeError('navigation expansion preference was not retained')
    browser.cdp.call('Emulation.setEmulatedMedia', {'features':[{'name':'prefers-reduced-motion','value':'reduce'}]})
    try:
        reduced = browser.evaluate("getComputedStyle(document.querySelector('.nav-group-chevron')).transitionDuration")
        if reduced not in ('0s','0s, 0s'):
            raise RuntimeError(f'reduced-motion transition remains active: {reduced}')
    finally:
        browser.cdp.call('Emulation.setEmulatedMedia', {'features':[]})
    if mobile:
        browser.evaluate("document.querySelector('.sidebar-close').click()")
        browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open')")
    return [
        {'name':'平台四组导航、当前报表组自动展开且当前项滚入视野','observation':report},
        {'name':'周期预算直链及同组路由恢复资金组与当前项，分组状态写入会话偏好','observation':periodic},
        {'name':'prefers-reduced-motion 关闭分组动画','observation':{'transitionDuration':reduced}},
    ]


def check_mobile_navigation(browser: Browser) -> dict:
    browser.navigate('/platform/reports','运营与成本报表')
    def key(name: str, shift=False):
        for kind in ('keyDown','keyUp'):
            browser.cdp.call('Input.dispatchKeyEvent',{'type':kind,'key':name,'code':name,'windowsVirtualKeyCode':27 if name=='Escape' else 9,'modifiers':8 if shift else 0})
    browser.evaluate("document.querySelector('.mobile-menu').click()")
    browser.wait("document.querySelector('.sidebar').classList.contains('is-mobile-open') && document.activeElement===document.querySelector('.sidebar-close') && document.body.style.overflow==='hidden' && !document.querySelector('.sidebar').inert")
    key('Tab',True)
    browser.wait("document.activeElement===document.querySelector('.sidebar .brand')")
    key('Tab',True)
    browser.wait("document.querySelector('.sidebar').contains(document.activeElement) && document.activeElement!==document.querySelector('.sidebar-close') && document.activeElement!==document.querySelector('.sidebar .brand')")
    key('Tab')
    browser.wait("document.activeElement===document.querySelector('.sidebar .brand')")
    key('Escape')
    browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open') && document.querySelector('.sidebar').inert && document.body.style.overflow!=='hidden' && document.activeElement===document.querySelector('.mobile-menu')")
    browser.evaluate("document.querySelector('.mobile-menu').click()")
    browser.wait("document.activeElement===document.querySelector('.sidebar-close')")
    browser.evaluate("document.querySelector('.sidebar-close').click()")
    browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open')")
    browser.evaluate("document.querySelector('.mobile-menu').click()")
    browser.wait("document.body.style.overflow==='hidden'")
    browser.viewport(1440,1000)
    browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open') && !document.querySelector('.sidebar').inert && document.body.style.overflow!=='hidden'")
    browser.viewport(390,844)
    browser.wait("document.querySelector('.sidebar').inert && document.body.style.overflow!=='hidden'")
    browser.evaluate("document.querySelector('.mobile-menu').click()")
    browser.wait("document.querySelector('.sidebar').classList.contains('is-mobile-open') && document.activeElement===document.querySelector('.sidebar-close')")
    browser.evaluate("document.querySelector('.sidebar-nav').scrollTop=0")
    browser.evaluate("document.querySelector('.sidebar-close').click()")
    browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open')")
    browser.evaluate("document.querySelector('.mobile-menu').click()")
    browser.wait("document.querySelector('.sidebar').classList.contains('is-mobile-open')")
    current_nav_visible(browser)
    observation=browser.evaluate("(()=>({drawerOpen:document.querySelector('.sidebar').classList.contains('is-mobile-open'),focusInside:document.querySelector('.sidebar').contains(document.activeElement),bodyLocked:document.body.style.overflow==='hidden',ariaExpanded:document.querySelector('.mobile-menu').getAttribute('aria-expanded'),scrollWidth:document.documentElement.scrollWidth,viewport:innerWidth}))()")
    if not observation['drawerOpen'] or not observation['focusInside'] or not observation['bodyLocked'] or observation['ariaExpanded']!='true' or observation['scrollWidth']>observation['viewport']:
        raise RuntimeError(f'mobile navigation observation failed: {observation}')
    return {'name':'390px 抽屉焦点圈定/返回、Escape、关闭按钮、滚动锁、断点切换、重开定位与当前项可见','observation':observation}


def run(args: argparse.Namespace) -> int:
    root = pathlib.Path(__file__).resolve().parent.parent
    output = pathlib.Path(args.output).resolve()
    output.mkdir(parents=True, exist_ok=False)
    commit = subprocess.run(["git", "rev-parse", "HEAD"], cwd=root, text=True, capture_output=True, check=True).stdout.strip()
    if args.final:
        dirty = subprocess.run(["git", "status", "--porcelain"], cwd=root, text=True, capture_output=True, check=True).stdout.strip()
        if dirty:
            raise RuntimeError("final browser evidence requires a clean worktree")
        if not args.accounts_file:
            raise RuntimeError("final browser evidence requires the protected harness account file")
    admin_password = pathlib.Path(args.admin_password_file).read_text().strip()
    account_payload = json.loads(pathlib.Path(args.accounts_file).read_text()) if args.accounts_file else {}
    if account_payload and account_payload.get("base_url") != args.base_url.rstrip("/"):
        raise RuntimeError("browser account file belongs to a different base URL")
    accounts = account_payload.get("accounts", account_payload)
    runtime = final_runtime_metadata(root, commit, args.app_container, args.worker_container, args.ui_mock_image) if args.final else {}
    ui_mock_image = runtime["image_id"] if args.final else args.ui_mock_image
    evidence = Evidence(output, commit, args.base_url, args.final, runtime)
    browser = Browser(args.base_url, output)
    mock_runtime = None
    try:
        k3_fixture = None
        if accounts:
            browser.login("admin@example.com", admin_password)
            browser.reauth(admin_password)
            browser.publish_models([row["public_name"] for row in account_payload.get("models", [])])
            k3_fixture = seed_k3_dynamic(browser, account_payload["tenant"]["id"], account_payload["tenant"]["price_group_id"])
            browser.logout()
        for viewport, width, height in VIEWPORTS:
            browser.viewport(width, height)
            checks = [check_page(browser, "/pricing", "公共默认价")]
            if account_payload.get("models"):
                public_name = account_payload["models"][0]["public_name"]
                browser.wait(f"document.body.innerText.includes({json.dumps(public_name)})")
                checks.append({"name": "公开价格页展示已发布模型与当前价格", "model": public_name})
            if k3_fixture:
                checks.append(browser.check_k3_pricing_disclosure(viewport))
            evidence.record(browser, "P1-CAT-01", viewport, width, checks, args.final)
        browser.login("admin@example.com", admin_password)
        release_fixture = record_mock_release_evidence(browser, commit) if accounts else None
        chat_model = next((row["public_name"] for row in account_payload.get("models", []) if row.get("protocol") == "openai_chat"), "")
        for viewport, width, height in VIEWPORTS:
            browser.viewport(width, height)
            admin_checks = [check_page(browser, path, expected) for path, expected in ADMIN_PAGES]
            if accounts:
                admin_checks.append(check_periodic_target_picker(browser, account_payload['tenant']))
                admin_checks.append(check_page(browser, "/platform/periodic-budget?tenant=" + account_payload["tenant"]["id"], "客户周期预算"))
            else:
                admin_checks.append(check_periodic_target_picker_empty(browser))
            if release_fixture:
                admin_checks.append(check_release_dialog(browser, "/platform/channels", release_fixture["channel"], release_fixture))
                close_release_dialog(browser)
                admin_checks.append(check_release_dialog(browser, "/platform/catalog", release_fixture["model"], release_fixture))
            evidence.record(browser, "P1-UI-02", viewport, width, admin_checks, args.final)
            if release_fixture:
                close_release_dialog(browser)
            if accounts:
                if k3_fixture:
                    admin_checks.append(browser.check_k3_route_history(k3_fixture, viewport))
                    admin_checks.append(browser.check_offer_routing(k3_fixture, viewport))
                admin_checks.append(browser.check_route_history_rollback(chat_model))
                admin_checks.append(browser.check_route_edit_preserves_policy(chat_model, viewport))
            admin_checks.extend(check_platform_navigation(browser))
            if viewport == 'mobile390':
                admin_checks.append(check_mobile_navigation(browser))
            evidence.record(browser, "P1-UI-02", viewport, width, admin_checks, args.final)
            if viewport == 'mobile390':
                browser.evaluate("document.querySelector('.sidebar-close').click()")
                browser.wait("!document.querySelector('.sidebar').classList.contains('is-mobile-open')")
            evidence.record(browser, "P1-OP-01", viewport, width, [check_page(browser, "/platform/alerts", "经营告警"), check_page(browser, "/platform/audit", "操作审计")], args.final)
            report_checks = [check_page(browser, "/platform/reports", "运营与成本报表")]
            if viewport == "desktop":
                report_checks.append(browser.download_report_csv(output / "downloads"))
            evidence.record(browser, "P1-RP-01", viewport, width, report_checks, args.final)
            evidence.record(browser, "P1-PR-02", viewport, width, [check_page(browser, "/platform/price-groups", "价格组与租户定价")], args.final)
        alert_label = ""
        if accounts:
            alert_label = "phase1-browser-alert-" + uuid.uuid4().hex[:10]
            browser.reauth(admin_password)
            browser.enable_voucher_policy()
            alert_account = browser.create_procurement_account("phase1-browser-account-" + uuid.uuid4().hex[:10])
            browser.create_budget_alert(alert_account, alert_label)
        if accounts:
            if args.ui_mock_image:
                mock_runtime = start_ui_mock(args.app_container, ui_mock_image)
            owner = accounts["owner"]
            browser.logout()
            browser.login(owner["email"], owner["password"])
            totp_secret = browser.enable_mfa()
            browser.logout()
            browser.login_mfa(owner["email"], owner["password"], totp_secret)
            new_password = "phase1-browser-" + secrets.token_urlsafe(18)
            browser.reauth(owner["password"], totp_secret)
            browser.change_password(owner["password"], new_password, totp_secret)
            owner["password"] = new_password
            browser.login_mfa(owner["email"], new_password, totp_secret)
            browser.reauth(new_password, totp_secret)
            model_rows = account_payload.get("models", [])
            chat_model = next((row["public_name"] for row in model_rows if row.get("protocol") == "openai_chat"), "")
            playground = browser.create_key_use_playground_and_revoke("phase1-browser-" + uuid.uuid4().hex[:10], chat_model)
            k3_playground = browser.k3_dynamic_echo_and_request_detail() if k3_fixture else None
            identity_actions = [{"name": "TOTP 已启用并用动态码重新登录；密码修改后再次通过 MFA；敏感操作再认证成功"}]
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-UI-01", viewport, width, [*([playground] if viewport == "desktop" else []), playground["tool"][viewport], *([k3_playground["checks"][viewport]] if k3_playground else []), *[check_page(browser, path, expected) for path, expected in CUSTOMER_PAGES]], args.final)
                evidence.record(browser, "P1-ID-02", viewport, width, [*identity_actions, check_page(browser, "/security", "已启用")], args.final)
                alias_checks = [check_page(browser, "/models", "模型与价格")]
                for row in model_rows:
                    browser.wait(f"document.body.innerText.includes({json.dumps(row['alias'])})")
                alias_checks.append({"name": "六个模型别名均在客户目录显示；部署 harness 已断言六协议别名实际调用"})
                evidence.record(browser, "P1-CAT-02", viewport, width, alias_checks, args.final)
            browser.logout()
            operator = accounts["operator"]
            browser.login(operator["email"], operator["password"])
            browser.reauth(operator["password"])
            business_ref = "phase1-browser-credit-" + uuid.uuid4().hex[:12]
            browser.create_credit(account_payload["tenant"]["name"], business_ref)
            approval_refund_id = browser.create_refund(account_payload["tenant"]["name"], playground["settlement_id"])
            tenant_id = account_payload["tenant"]["id"]
            lookup_failures = playground["lookup_failure_ids"]
            wallet_orders_to_reject = {}
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                wallet_orders_to_reject[viewport] = browser.create_pending_wallet_orders(
                    account_payload["tenant"]["id"], playground["settlement_id"])
                wallet_orders_to_withdraw = browser.create_pending_wallet_orders(
                    account_payload["tenant"]["id"], playground["settlement_id"])
                evidence.record(browser, "P1-FN-02", viewport, width, [
                    browser.terminate_pending_wallet_orders(wallet_orders_to_withdraw, "withdraw")
                ], args.final)
                operator_link = browser.check_request_reconciliation(lookup_failures[viewport], tenant_id, "finance_operator")
                evidence.record(browser, "P1-FN-02", viewport, width, [operator_link], args.final)
            purpose = "phase1-browser-voucher-" + uuid.uuid4().hex[:12]
            voucher_code = browser.create_voucher_batch(purpose)
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-FN-02", viewport, width, [{"name": f"finance_operator 通过 UI 创建独立核款单 {business_ref}，并对真实 settlement 创建小额退款"}, check_page(browser, "/platform/credits", "人工核款")], args.final)
                evidence.record(browser, "P1-FN-03", viewport, width, [{"name": "finance_operator 通过 UI 发行单张券并安全清除一次性明文"}, check_page(browser, "/platform/vouchers", "运营赠额券")], args.final)
            browser.logout()
            approver = accounts["approver"]
            browser.login(approver["email"], approver["password"])
            browser.reauth(approver["password"])
            browser.approve_credit(business_ref)
            browser.approve_refund(approval_refund_id)
            browser.approve_voucher_batch(purpose)
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-FN-02", viewport, width, [
                    {"name": "finance_approver 通过 UI 完成独立核款与消费退款审批"},
                    browser.terminate_pending_wallet_orders(wallet_orders_to_reject[viewport], "reject"),
                    check_page(browser, "/platform/credits", "已批准"),
                ], args.final)
                evidence.record(browser, "P1-FN-03", viewport, width, [{"name": "finance_approver 通过 UI 完成独立券批次审批"}, check_page(browser, "/platform/vouchers", "运营赠额券")], args.final)
            browser.logout()
            browser.login_mfa(owner["email"], new_password, totp_secret)
            browser.reauth(new_password, totp_secret)
            browser.redeem_voucher(voucher_code)
            voucher_code = ""
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-FN-03", viewport, width, [{"name": "owner 通过 UI 兑换已审批券并形成唯一入账回执"}, check_page(browser, "/wallet", "兑换明细核查")], args.final)
            browser.logout()
            browser.login("admin@example.com", admin_password)
            browser.reauth(admin_password)
            alert_result = browser.acknowledge_budget_alert(alert_label)
            gateway_history_fixture = seed_gateway_probe_history(browser, mock_runtime[1] / "config.json") if mock_runtime else None
            impact_fixture = seed_gateway_probe_history(browser, mock_runtime[1] / "config.json", with_impact=True) if mock_runtime else None
            if impact_fixture:
                record_gateway_boundaries(browser, evidence, final=args.final, new_api=impact_fixture)
            direct_history = channel_request_history_fixture(browser, playground["request_id"])
            if direct_history["kind"] != "direct":
                raise RuntimeError("029 channel history success fixture did not use a direct binding")
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                if gateway_history_fixture and mock_runtime:
                    history = check_gateway_probe_history(browser, gateway_history_fixture, mock_runtime[0])
                    evidence.record(browser, "P1-UI-02", viewport, width, [history], args.final)
                    close_gateway_probe_history(browser)
                if impact_fixture:
                    impact = check_channel_version_impact(browser, impact_fixture, republished=False)
                    evidence.record(browser, "P1-UI-02", viewport, width, [impact], args.final)
                    browser.click_text("关闭", f"{CHANNEL_IMPACT} .el-dialog__footer button")
                    browser.wait(f"!document.querySelector({json.dumps(CHANNEL_IMPACT)})")
                if impact_fixture and viewport == "desktop":
                    # Repeat the export after seeding the legacy observations.
                    download = browser.download_report_csv(output / "downloads" / "gateway")
                    check_gateway_dom(browser)
                    evidence.record(browser, "P1-RP-01", viewport, width, [download], args.final)
                evidence.record(browser, "P1-OP-01", viewport, width, [alert_result, check_page(browser, "/platform/alerts", "共同确认"), check_page(browser, "/platform/audit", "操作审计")], args.final)
                evidence.record(browser, "P1-RP-01", viewport, width, [check_gateway_request_impact(browser)], args.final)
                failed_history = channel_request_history_fixture(browser, lookup_failures[viewport])
                quality = check_upstream_quality(browser, failed_history, output / "P1-RP-01" / f"{viewport}-quality.png")
                evidence.record(browser, "P1-RP-01", viewport, width, [quality], args.final)
                lookup = browser.check_platform_request_lookup(playground["request_id"], playground["settlement_id"], lookup_failures[viewport])
                admin_link = browser.check_request_reconciliation(lookup_failures[viewport], tenant_id, "admin", from_lookup=True)
                evidence.record(browser, "P1-RP-01", viewport, width, [lookup, admin_link], args.final)
                direct = check_channel_request_history_success(browser, direct_history, direct_history["version_id"], output / "P1-UI-02" / f"{viewport}-channel-direct.png")
                failed = check_channel_request_history_failure(browser, failed_history)
                evidence.record(browser, "P1-RP-01", viewport, width, [direct, failed], args.final)
            if impact_fixture:
                browser.api(f"/api/platform/models/{impact_fixture['model_id']}/bindings", "PUT", {
                    "expected_revision": impact_fixture["revision"],
                    "bindings": [{**impact_fixture["binding"], "expected_channel_version_id": impact_fixture["current"]}],
                })
                for viewport, width, height in VIEWPORTS:
                    browser.viewport(width, height)
                    impact = check_channel_version_impact(browser, impact_fixture, republished=True)
                    evidence.record(browser, "P1-UI-02", viewport, width, [impact], args.final)
            channel = next(row for row in browser.api("/api/platform/channels")["data"] if row["id"] == direct_history["channel_id"])
            updated = browser.api(f"/api/platform/channels/{channel['id']}", "PATCH", {"data_region": channel["data_region"]})["data"]
            current = updated["channel_version_id"]
            if current == direct_history["version_id"]:
                raise RuntimeError("channel request history fixture did not append an empty current version")
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                previous = check_channel_request_history_success(browser, direct_history, current, output / "P1-UI-02" / f"{viewport}-channel-old.png")
                evidence.record(browser, "P1-RP-01", viewport, width, [previous], args.final)
                evidence.record(browser, "P1-RP-01", viewport, width, [browser.check_supply_execution(direct_history, gateway=gateway_history_fixture)], args.final)
            cash_refunds_to_close = browser.prepare_ineligible_cash_refunds(account_payload["tenant"]["id"])
            browser.logout()
            browser.login(approver["email"], approver["password"])
            browser.reauth(approver["password"])
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-FN-02", viewport, width, [browser.close_ineligible_cash_refund(cash_refunds_to_close[viewport])], args.final)
                released_link = browser.check_request_reconciliation(lookup_failures[viewport], tenant_id, "finance_approver")
                evidence.record(browser, "P1-FN-02", viewport, width, [released_link], args.final)
                evidence.record(browser, "P1-RP-01", viewport, width, [released_link], args.final)
            browser.navigate("/")
            browser.logout()
            browser.login(operator["email"], operator["password"])
            browser.reauth(operator["password"])
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                evidence.record(browser, "P1-FN-02", viewport, width, [browser.reissue_cash_refund(cash_refunds_to_close[viewport]), check_page(browser, "/platform/cash-refunds", "现金退款")], args.final)
            browser.logout()
            for viewport, width, height in VIEWPORTS:
                browser.viewport(width, height)
                browser.login("admin@example.com", admin_password)
                browser.reauth(admin_password)
                role_change = browser.check_platform_account_role(width, height)
                evidence.record(browser, "P1-ID-02", viewport, width, [role_change, check_page(browser, "/platform/users", "平台账号")], args.final)
                if viewport == "desktop":
                    observer = browser.check_platform_observer(k3_fixture, direct_history, gateway_history_fixture)
                    evidence.record(browser, "P1-ID-02", viewport, width, [observer], args.final)
                transfer = browser.check_tenant_ownership_transfer()
                evidence.record(browser, "P1-ID-02", viewport, width, [transfer], args.final)
                browser.logout()
    finally:
        browser.close()
        stop_ui_mock(mock_runtime)
    if args.final:
        evidence.value["gateway_boundary_scan"] = check_gateway_artifacts(output, args.app_container, args.worker_container)
    evidence.complete(args.final)
    print(json.dumps({"status": "PASS" if args.final else "PREVIEW", "evidence": str(output / "browser-evidence.json"), "items": len(evidence.value["items"])}, ensure_ascii=False))
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", default="http://127.0.0.1:18081")
    parser.add_argument("--admin-password-file", required=True)
    parser.add_argument("--accounts-file")
    parser.add_argument("--app-container", default="moni-phase1-browser-app")
    parser.add_argument("--worker-container", default="moni-phase1-browser-worker")
    parser.add_argument("--ui-mock-image")
    parser.add_argument("--output", required=True)
    parser.add_argument("--final", action="store_true")
    args = parser.parse_args()
    if not pathlib.Path(CHROME).is_file():
        parser.error("Google Chrome is required for isolated browser acceptance")
    if args.accounts_file and not args.ui_mock_image:
        parser.error("--ui-mock-image is required for the real Playground browser check")
    return run(args)


if __name__ == "__main__":
    raise SystemExit(main())
