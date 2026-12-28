#!/usr/bin/env python3
import importlib.util
import base64
import json
import pathlib
import socket
import tempfile
import unittest
from unittest import mock

SCRIPT = pathlib.Path(__file__).with_name("phase1_browser_qa.py")
SPEC = importlib.util.spec_from_file_location("phase1_browser_qa", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class BrowserProtocolTest(unittest.TestCase):
    def test_supply_execution_requires_selection_details_links_and_get_only_refresh(self):
        valid = {
            "channel_selected": True, "detail_loaded": True, "old_version_visible": True,
            "request_link": True, "version_link": True, "history_link": True,
            "refresh_get_only": True, "forbidden_writes": True,
            "width": {"document": 1440, "body": 1440, "viewport": 1440},
        }
        MODULE.validate_supply_execution(valid, observer=False, viewport="desktop")
        observer = {**valid, "width": {"document": 390, "body": 390, "viewport": 390}}
        MODULE.validate_supply_execution(observer, observer=True, viewport="mobile390")
        for key in ("channel_selected", "detail_loaded", "old_version_visible", "request_link",
                    "version_link", "history_link", "refresh_get_only", "forbidden_writes"):
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                MODULE.validate_supply_execution({**valid, key: False}, observer=False, viewport="desktop")
        with self.assertRaises(RuntimeError):
            MODULE.validate_supply_execution({**valid, "width": {"document": 1441, "body": 1440, "viewport": 1440}}, observer=False, viewport="desktop")

    def test_profit_cards_keep_null_zero_sign_and_currency(self):
        report = {"unknown_provider_costs": 0, "unsettled_requests": 0, "gross_margin_currency": "USD",
                  "provisional_gross_margin": "-1000000001", "bill_confirmed_gross_margin": None}
        cards = [["暂估贡献毛利", "−$1,000.000001"], ["账单确认贡献毛利", "待核对"]]
        MODULE.validate_profit_cards(report, cards)
        for incorrect in (cards[::-1], cards[:1], [cards[0], ["账单确认贡献毛利", "$0.000000"]]):
            with self.assertRaises(RuntimeError):
                MODULE.validate_profit_cards(report, incorrect)
        with self.assertRaises(RuntimeError):
            MODULE.validate_profit_cards({**report, "unknown_provider_costs": 1}, cards)

    def test_k3_detail_rejects_unlabelled_values_and_shifted_fields(self):
        rows = [["DT", "服务档位"], ["DD", "standard"], ["DT", "物理模型 ID"], ["DD", "pid"],
                ["DT", "收费状态"], ["DD", "已结算"]]
        expected = {"服务档位": "standard", "物理模型 ID": "pid", "收费状态": "已结算"}
        MODULE.validate_k3_detail(rows, expected)
        for broken in (rows[:2] + rows[3:], rows[:2] + rows[4:], rows[:-1], rows + rows,
                       rows[:3] + [rows[-1], rows[4], rows[3]]):
            with self.assertRaises(RuntimeError):
                MODULE.validate_k3_detail(broken, expected)

    def test_k3_stream_requires_logical_model_and_single_final_usage(self):
        def event(**fields):
            return "data: " + json.dumps({"model": "k3-dynamic", **fields}) + "\n\n"

        text = event(choices=[{"delta": {"content": "ok"}}])
        stop = event(choices=[{"delta": {}, "finish_reason": "stop"}])
        usage = event(choices=[], usage={"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15})
        done = "data: [DONE]\n\n"
        wire = text + stop + usage + done
        self.assertEqual(MODULE.validate_k3_stream(wire), {"chunks": 3, "input_tokens": 10, "output_tokens": 5})
        for invalid in [wire.replace("k3-dynamic", "deepseek-chat", 1),
                        text + stop + usage.replace("k3-dynamic", "glm-4.7-air") + done,
                        text + stop + done, text + usage + done, text + stop + usage, wire + done,
                        text + stop + usage + usage + done, wire.replace('"total_tokens": 15', '"total_tokens": 14')]:
            with self.assertRaises(RuntimeError):
                MODULE.validate_k3_stream(invalid)

    def test_reconciliation_deadline_compares_exact_fractional_instants(self):
        parse = MODULE.parse_reconciliation_deadline
        self.assertEqual(parse("2026-12-11T08:39:33.99214Z"), parse("2026-12-11T16:39:33.992140+08:00"))
        self.assertNotEqual(parse("2026-12-11T08:39:33.99214Z"), parse("2026-12-11T08:39:33.992141Z"))
        self.assertEqual(parse("2026-12-11T08:39:33Z"), parse("2026-12-11T08:39:33.000Z"))

    def test_totp_matches_rfc6238_sha1_vector(self):
        with mock.patch.object(MODULE.time, "time", return_value=59):
            secret = base64.b32encode(b"12345678901234567890").decode()
            self.assertEqual("287082", MODULE.totp_code(secret))

    def test_row_action_waits_for_visible_table_rendering(self):
        browser = MODULE.Browser.__new__(MODULE.Browser)
        browser.evaluate = mock.Mock(side_effect=[False, True])
        browser.wait = lambda expression: MODULE.Browser.wait(browser, expression)
        with mock.patch.object(MODULE.time, "sleep"):
            browser.click_row_action("model", "公开设置")
        self.assertEqual(2, browser.evaluate.call_count)

    def test_offer_workbench_requires_managed_contract_evidence_and_readonly_replay(self):
        validate = MODULE.validate_offer_routing
        good = {"managed": True, "revision": 2, "edit": False, "publication": True,
                "disclosed": True, "evidence": 2, "policy": True, "priced": True,
                "candidates": ["deepseek-chat", "glm-4.7-air"], "fits": True}
        validate(good, 2, observer=False)
        validate(dict(good, publication=False, verdict="matched"), 2, observer=True)
        for key, broken in [("managed", False), ("revision", 1), ("edit", True),
                            ("disclosed", False), ("evidence", 1), ("candidates", ["deepseek-chat"]),
                            ("policy", False), ("priced", False), ("fits", False)]:
            with self.assertRaises(RuntimeError):
                validate({**good, key: broken}, 2, observer=False)
        for broken in (good, dict(good, publication=False, verdict="recorded"),
                       dict(good, publication=True, verdict="matched")):
            with self.assertRaises(RuntimeError):
                validate(broken, 2, observer=True)

    def test_managed_history_requires_notice_and_disabled_historical_and_active_buttons(self):
        validate = MODULE.validate_k3_route_history
        older = {"revision": 1, "active": False, "disabled": True}
        current = {"revision": 2, "active": True, "disabled": True}
        valid = {"notice": True, "catalog_notice": True, "edit_disabled": True,
                 "older_visible": True, "fits": True, "rows": [current, older]}
        validate(valid, 2)
        for sample in [
            *({field: False} for field in ("notice", "catalog_notice", "edit_disabled", "older_visible", "fits")),
            {"rows": [current]},
            {"rows": [older]},
            {"rows": [current, {**older, "disabled": False}]},
            {"rows": [current, {**older, "disabled": None}]},
            {"rows": [current, {**older, "active": True}]},
            {"rows": [{**current, "disabled": False}, older]},
        ]:
            with self.subTest(sample=sample), self.assertRaises(RuntimeError):
                validate({**valid, **sample}, 2)
        observer = {**valid, "edit_disabled": None, "rows": [{**row, "disabled": None} for row in valid["rows"]]}
        validate(observer, 2, observer=True)
        for sample in [valid, {**observer, "edit_disabled": True}, {**observer, "rows": valid["rows"]}]:
            with self.subTest(sample=sample), self.assertRaises(RuntimeError):
                validate(sample, 2, observer=True)

    def test_public_model_is_not_toggled_off_when_already_public(self):
        class FakeBrowser:
            def __init__(self):
                self.expressions = []

            def navigate(self, path, expected):
                pass

            def click_row_action(self, model, action):
                pass

            def wait(self, expression):
                pass

            def click_text(self, text, selector="button"):
                pass

            def evaluate(self, expression):
                self.expressions.append(expression)
                if "aria-checked" in expression:
                    return True
                return None

        browser = FakeBrowser()
        MODULE.Browser.publish_models(browser, ["model"])
        self.assertEqual(1, len(browser.expressions))

    def test_fresh_totp_never_reuses_a_successful_step(self):
        browser = MODULE.Browser.__new__(MODULE.Browser)
        browser.totp_last_step = -1
        secret = base64.b32encode(b"12345678901234567890").decode()
        with mock.patch.object(MODULE.time, "time", return_value=59):
            first = browser.fresh_totp(secret)
            with mock.patch.object(MODULE.time, "sleep") as sleep:
                sleep.side_effect = lambda _: setattr(MODULE.time, "time", mock.Mock(return_value=60))
                second = browser.fresh_totp(secret)
        self.assertNotEqual(first, second)
        self.assertEqual(2, browser.totp_last_step)
        sleep.assert_called_once()

    def test_login_pacing_preserves_server_burst(self):
        browser = MODULE.Browser.__new__(MODULE.Browser)
        browser.last_login = 0.0
        with mock.patch.object(MODULE.time, "monotonic", side_effect=[100.0, 100.0, 100.0, 112.05]), mock.patch.object(MODULE.time, "sleep") as sleep:
            browser.pace_login()
            browser.pace_login()
        sleep.assert_called_once_with(12.05)
        self.assertEqual(112.05, browser.last_login)

    def cdp_pair(self):
        left, right = socket.socketpair()
        cdp = MODULE.CDP.__new__(MODULE.CDP)
        cdp.socket = left
        cdp.next_id = 0
        self.addCleanup(left.close)
        self.addCleanup(right.close)
        return cdp, right

    def test_receives_fragmented_json_and_answers_ping(self):
        cdp, peer = self.cdp_pair()
        peer.sendall(b"\x89\x01x")
        # Split a valid response into two WebSocket frames after a ping.
        first = b'{"id"'
        second = b':1}'
        peer.sendall(b"\x01" + bytes([len(first)]) + first + b"\x80" + bytes([len(second)]) + second)
        opcode, payload = cdp._receive_frame()
        self.assertEqual(1, opcode)
        self.assertEqual({"id": 1}, json.loads(payload))
        pong = peer.recv(2)
        self.assertEqual(10, pong[0] & 0x0F)

    def test_network_capture_includes_websocket_attempts(self):
        cdp, peer = self.cdp_pair()
        cdp.network_requests = []
        for event in [
            {"method": "Network.requestWillBeSent", "params": {"request": {"method": "GET", "url": "https://test.invalid"}}},
            {"method": "Network.webSocketCreated", "params": {"url": "wss://test.invalid"}},
            {"id": 1, "result": {}},
        ]:
            raw = json.dumps(event, separators=(",", ":")).encode()
            peer.sendall(bytes([129, len(raw)]) + raw)
        cdp.call("Network.disable")
        self.assertEqual([("GET", "https://test.invalid"), ("WS", "wss://test.invalid")], cdp.network_requests)

    def test_alert_quality_rate_inputs_must_show_basis_point_units(self):
        check = MODULE.validate_alert_quality_units
        check(["触发阈值（万分比）", "恢复阈值（万分比）"])
        for labels in [["触发阈值（%）", "恢复阈值（%）"], ["触发阈值（万分比）", ""], ["", "恢复阈值（万分比）"]]:
            with self.subTest(labels=labels), self.assertRaises(RuntimeError):
                check(labels)

    def test_alert_quality_reads_reject_global_or_mismatched_requests_even_before_a_correct_read(self):
        validate = MODULE.validate_alert_quality_reads
        origin = "http://127.0.0.1:18081"
        endpoint = origin + "/api/platform/gateway-monitor/upstream?"
        target = {"version_id": "25622e8f-ea1d-4ca3-afb1-e83d474bb711", "model": "qa/model+1", "window": "10m"}
        query = "window=10m&model=qa%2Fmodel%2B1&version_id=" + target["version_id"]
        good = ("GET", endpoint + query)
        asset = ("GET", origin + "/assets/main.js")
        self.assertEqual(1, validate(origin, [asset, good], target))
        for bad in [
            ("GET", endpoint + "window=24h"),
            ("GET", endpoint + query.replace("version_id=", "channel_id=")),
            ("GET", endpoint + query.replace("10m", "15m")),
            ("GET", endpoint + query.replace("model%2B1", "model")),
            ("GET", endpoint + query + "&version_id="),
            ("GET", endpoint + query + "&to=2026-01-02T00:00:00Z"),
            ("GET", "http://127.0.0.1:18082/private"),
            ("POST", origin + "/api/platform/alert-rules"),
            ("WS", "ws://127.0.0.1:18081/private"),
        ]:
            for reads in ([bad, good], [good, bad]):
                with self.subTest(reads=reads), self.assertRaises(RuntimeError) as error:
                    validate(origin, reads, target)
                self.assertNotIn(bad[1], str(error.exception))
        for missing in ([], [asset]):
            with self.assertRaises(RuntimeError):
                validate(origin, missing, target)

    def test_alert_quality_return_rechecks_the_view_and_network_after_reload(self):
        origin, version, model = "http://127.0.0.1:18081", "25622e8f-ea1d-4ca3-afb1-e83d474bb711", "qa-model"
        target = {"version_id": version, "model": model, "window": "10m"}
        view = {**target, "seconds": 600, "versions": [version], "empty": False}
        read = ("GET", origin + "/api/platform/gateway-monitor/upstream?window=10m&model=" + model + "&version_id=" + version)

        def check(after_reload, *, existing=True, reload_read=True):
            browser = mock.Mock(base_url=origin, output=pathlib.Path("output"))
            browser.evaluate.side_effect = [["触发阈值（万分比）", "恢复阈值（万分比）"], existing, None, view, 123, after_reload]
            browser.click_visible.side_effect = lambda selector: browser.cdp.network_requests.append(read)
            def command(method):
                if method == "Page.reload" and reload_read:
                    browser.cdp.network_requests.append(read)
            browser.cdp.call.side_effect = command
            try:
                result = MODULE.check_alert_quality_return(browser, version, model, browser.output / "test.png")
            finally:
                self.assertIsNone(browser.cdp.network_requests)
            self.assertEqual(result["same_origin_quality_gets"], {"opened": 1, "reloaded": 1})
            self.assertEqual(browser.check_browser_path.call_count, 2)
            browser.click_visible.assert_called_once_with('[data-testid="alert-open-quality"]')
            if existing:
                browser.fill.assert_not_called()
            else:
                browser.select_form_item.assert_called_once_with("观察窗口（秒）", "10 分钟")

        check(view, existing=False)
        check(view)
        check({**view, "versions": [], "empty": True})
        for changed in [{"versions": []}, {"versions": [version, "other"]}, {"version_id": "other"},
                        {"model": "another"}, {"window": "24h"}, {"seconds": 900}]:
            with self.subTest(changed=changed), self.assertRaises(RuntimeError):
                check({**view, **changed})
        with self.assertRaises(RuntimeError):
            check(view, reload_read=False)

    def test_gateway_reads_require_both_endpoints_and_only_same_origin_gets(self):
        origin = "http://127.0.0.1:18081"
        path = "/api/platform/channels/qa/"
        reads = [("GET", origin + path + name) for name in ("litellm", "admin-connector")]
        validate = MODULE.gateway_config_network
        self.assertEqual({"same_origin_gets": 2, "config_reads": 1, "connector_reads": 1, "websockets": 0},
                         validate(origin, reads, "qa", "litellm"))
        for attempt in [
            ("GET", "http://127.0.0.1:18082/private"),
            ("GET", "https://127.0.0.1:18081/private"),
            ("GET", "http://127.0.0.1@other.invalid/private"),
            ("GET", "file:///private"),
            ("WS", "ws://127.0.0.1:18082/private"),
            ("POST", origin + path + "litellm/refresh"),
            ("GET", origin + "/?value=AIGATELEGACYBOUNDARY"),
        ]:
            with self.assertRaises(RuntimeError) as caught:
                validate(origin, reads + [attempt], "qa", "litellm")
            self.assertNotIn(attempt[1], str(caught.exception))
            self.assertNotIn("AIGATELEGACYBOUNDARY", str(caught.exception))
        for entries in ([], reads[:1], reads[1:]):
            with self.assertRaises(RuntimeError):
                validate(origin, entries, "qa", "litellm")

    @unittest.skipUnless(pathlib.Path(MODULE.CHROME).is_file(), "isolated Chrome not installed")
    def test_gateway_dom_guard_checks_hidden_attributes_and_live_form_values(self):
        guard = MODULE.check_gateway_dom
        with tempfile.TemporaryDirectory() as directory:
            browser = MODULE.Browser("http://127.0.0.1:18081", pathlib.Path(directory))
            try:
                browser.evaluate("document.body.innerHTML='<div>ordinary</div>'")
                guard(browser)
                for fragment in ["<iframe></iframe>", "<div hidden title=AIGATELEGACYBOUNDARY></div>",
                                 "<div>AIGATELEGACYBOUNDARY</div>", "<input>", "<textarea></textarea>"]:
                    browser.evaluate(f"document.body.innerHTML={json.dumps(fragment)}")
                    browser.evaluate("document.body.firstElementChild.value='AIGATELEGACYBOUNDARY'")
                    with self.assertRaises(RuntimeError) as caught:
                        guard(browser)
                    self.assertNotIn("AIGATELEGACYBOUNDARY", str(caught.exception))
            finally:
                browser.close()

    def test_gateway_export_scan_covers_nested_csv_json_and_both_container_logs(self):
        scan = MODULE.check_gateway_artifacts
        marker = b"AIGATELEGACYBOUNDARY"
        with tempfile.TemporaryDirectory() as directory:
            output = pathlib.Path(directory)
            csv = output / "downloads" / "gateway" / "report.csv"
            csv.parent.mkdir(parents=True)
            summary = output / "browser-evidence.json"
            for path in (csv, summary):
                path.write_bytes(b"clean")
            with mock.patch.object(MODULE.subprocess, "run") as run:
                run.return_value = mock.Mock(returncode=0, stdout=b"clean", stderr=b"clean")
                self.assertEqual({"status": "PASS", "json_files": 1, "csv_files": 1, "container_logs": 2},
                                 scan(output, "app", "worker"))
                for path in (csv, summary):
                    path.write_bytes(marker)
                    with self.assertRaises(RuntimeError) as caught:
                        scan(output, "app", "worker")
                    self.assertNotIn(marker.decode(), str(caught.exception))
                    path.write_bytes(b"clean")
                for target in ("app", "worker"):
                    for stream in ("stdout", "stderr"):
                        def container_logs(command, **kwargs):
                            result = mock.Mock(returncode=0, stdout=b"clean", stderr=b"clean")
                            if command == ["docker", "logs", target]:
                                setattr(result, stream, marker)
                            return result
                        run.side_effect = container_logs
                        with self.assertRaises(RuntimeError) as caught:
                            scan(output, "app", "worker")
                        self.assertNotIn(marker.decode(), str(caught.exception))
                run.side_effect = None
                run.return_value = mock.Mock(returncode=1, stdout=b"", stderr=b"unavailable")
                with self.assertRaises(RuntimeError):
                    scan(output, "app", "worker")

    def test_preview_evidence_is_not_pass(self):
        class FakeBrowser:
            def screenshot(self, path):
                path.write_bytes(b"png")

        with tempfile.TemporaryDirectory() as directory:
            output = pathlib.Path(directory)
            evidence = MODULE.Evidence(output, "a" * 40, "http://127.0.0.1:18081", False)
            evidence.record(FakeBrowser(), "P1-CAT-01", "desktop", 1440, [{"name": "public catalog"}], False)
            record = evidence.value["items"]["P1-CAT-01"]["desktop"]
            self.assertEqual("PREVIEW", record["status"])
            self.assertNotIn("password", json.dumps(evidence.value).lower())
            self.assertTrue((output / "P1-CAT-01" / "desktop-01.png").is_file())

    def test_final_evidence_is_partial_until_the_entire_run_completes(self):
        class FakeBrowser:
            def screenshot(self, path):
                path.write_bytes(b"png")

        with tempfile.TemporaryDirectory() as directory:
            output = pathlib.Path(directory)
            evidence = MODULE.Evidence(output, "a" * 40, "http://127.0.0.1:18081", True)
            evidence.record(FakeBrowser(), "P1-CAT-01", "desktop", 1440, [{"name": "public catalog"}], True)
            partial = json.loads((output / "browser-evidence.json").read_text(encoding="utf-8"))
            self.assertEqual("PARTIAL", partial["status"])
            self.assertFalse(partial["completed"])
            evidence.complete(True)
            completed = json.loads((output / "browser-evidence.json").read_text(encoding="utf-8"))
            self.assertEqual("PASS", completed["status"])
            self.assertTrue(completed["completed"])

    def test_repeated_records_preserve_distinct_screenshots(self):
        class FakeBrowser:
            def screenshot(self, path):
                path.write_bytes(path.name.encode())

        with tempfile.TemporaryDirectory() as directory:
            output = pathlib.Path(directory)
            evidence = MODULE.Evidence(output, "a" * 40, "http://127.0.0.1:18081", True)
            evidence.record(FakeBrowser(), "P1-FN-03", "desktop", 1440, [{"name": "issued"}], True)
            evidence.record(FakeBrowser(), "P1-FN-03", "desktop", 1440, [{"name": "approved"}], True)
            first = output / "P1-FN-03" / "desktop-01.png"
            second = output / "P1-FN-03" / "desktop-02.png"
            self.assertEqual(b"desktop-01.png", first.read_bytes())
            self.assertEqual(b"desktop-02.png", second.read_bytes())
            record = evidence.value["items"]["P1-FN-03"]["desktop"]
            self.assertEqual("P1-FN-03/desktop-02.png", record["evidence"])
            self.assertEqual(["P1-FN-03/desktop-01.png"], record["additional_evidence"])

    def test_final_runtime_requires_one_clean_source_image(self):
        commit = "a" * 40
        tree = "b" * 40
        image = "sha256:" + "c" * 64

        def run_with_clean(clean):
            def fake_run(command, **kwargs):
                if command[:2] == ["git", "rev-parse"]:
                    return mock.Mock(stdout=tree + "\n")
                if command[:2] == ["docker", "inspect"]:
                    return mock.Mock(stdout=image + "\n")
                if command[:3] == ["docker", "image", "inspect"] and "{{.Id}}" in command:
                    return mock.Mock(stdout=image + "\n")
                if command[:3] == ["docker", "image", "inspect"]:
                    return mock.Mock(stdout=json.dumps({"ai.moni.phase1.source-commit": commit, "ai.moni.phase1.source-tree": tree, "ai.moni.phase1.source-clean": clean}) + "\n")
                raise AssertionError(command)

            with mock.patch.object(MODULE.subprocess, "run", side_effect=fake_run):
                return MODULE.final_runtime_metadata(pathlib.Path("/repo"), commit, "app", "worker", "image")

        metadata = run_with_clean("true")
        self.assertEqual(image, metadata["image_id"])
        self.assertEqual(tree, metadata["source_tree"])
        with self.assertRaisesRegex(RuntimeError, "clean commit"):
            run_with_clean("false")

    def test_final_mock_uses_immutable_verified_image(self):
        source = SCRIPT.read_text(encoding="utf-8")
        self.assertIn('ui_mock_image = runtime["image_id"] if args.final else args.ui_mock_image', source)
        self.assertIn("start_ui_mock(args.app_container, ui_mock_image)", source)

    def test_expected_guard_alert_is_distinct_from_unexpected_error(self):
        class FakeBrowser:
            def page_checks(self, path, expected):
                return {"path": path, "hasError": True, "scrollWidth": 390, "bodyScrollWidth": 390, "viewport": 390}

        observation = MODULE.check_expected_alert(FakeBrowser(), "/platform/periodic-budget", "预算目标无效")
        self.assertTrue(observation["hasError"])

    def test_horizontal_page_overflow_fails(self):
        class FakeBrowser:
            def page_checks(self, path, expected):
                return {"path": path, "hasError": False, "scrollWidth": 500, "bodyScrollWidth": 500, "viewport": 390}

        with self.assertRaisesRegex(RuntimeError, "horizontal page overflow"):
            MODULE.check_page(FakeBrowser(), "/platform/reports", "运营与成本报表")


if __name__ == "__main__":
    unittest.main()
