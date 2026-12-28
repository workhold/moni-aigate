"""Exercise the local ZQ cancellation fixture through Chrome without intercepting HTTP."""

import json
import os
from pathlib import Path
import sys
import urllib.parse

from phase1_browser_qa import Browser

PANEL = '[data-testid="zq-credit-panel"]'
ACTION = '[data-testid="zq-credit-fetch"]'


def check(params, role):
    base = params["base"]
    url = urllib.parse.urlparse(base)
    if url.hostname != "127.0.0.1" or url.scheme != "http":
        raise RuntimeError("requires the local test server")
    page = "/platform/request-profit?" + urllib.parse.urlencode({
        "request_id": params["request"], "tenant_id": params["tenant"], "source": "text",
    })
    width = params["width"]
    output = Path(os.environ["ZQ_BROWSER_OUTPUT"])
    browser = Browser(base, output)
    try:
        browser.viewport(width, 844 if width == 390 else 1000)
        cookie = {"name": "moni_session", "value": params[role], "url": base, "httpOnly": True}
        if not browser.cdp.call("Network.setCookie", cookie)["success"]:
            raise RuntimeError("could not open the test session")
        network = []
        browser.cdp.network_requests = network
        browser.cdp.call("Network.enable")
        browser.navigate(page, "请求与利润")
        action = f"!!document.querySelector({json.dumps(ACTION)})"
        text = f"(document.querySelector({json.dumps(PANEL)})?.innerText || '')"
        if role == "admin":
            browser.wait(action)
            browser.click_visible('section[aria-label="按请求 ID 查单"] button[type="submit"]')
            browser.wait(f"{action} && !document.querySelector('.lookup-form .is-loading')")
            if any(method == "POST" for method, _ in network):
                raise RuntimeError("initial lookup or refresh triggered a write")
            browser.click_visible(ACTION)
        browser.wait(f"{text}.includes('0.94588')")
        browser.navigate("/platform/request-profit", "请求与利润")
        browser.wait(f"!document.querySelector({json.dumps(PANEL)})")
        browser.navigate(page, "请求与利润")
        browser.wait(f"{text}.includes('0.94588')")
        value = browser.evaluate(text)
        if not all(item in value for item in ("0.05412", "客户已取消", "待核对", "账单实扣 1 credits", "取整规则未核实")):
            raise RuntimeError("incorrect debit, cancellation or rounding state after reload")
        posts = [path for method, path in network if method == "POST"]
        expected = base + "/api/platform/requests/" + params["request"] + "/zq-credit"
        if posts != ([expected] if role == "admin" else []) or browser.evaluate(action):
            raise RuntimeError("unexpected command or role visibility")
        browser.check_page_width("ZQ credit")
        if not browser.evaluate(f"""(() => {{
            const panel = document.querySelector({json.dumps(PANEL)});
            panel.scrollIntoView({{block:'center'}});
            return innerWidth === {width} && panel.clientWidth > 0 && panel.scrollWidth <= panel.clientWidth + 1;
        }})()"""):
            raise RuntimeError("ZQ credit panel does not fit the viewport")
        browser.screenshot(output / f"{width}-{role}.png")
        print(f"ZQ {role} width={width} observed after reopening")
    finally:
        browser.close()


if __name__ == "__main__":
    fixture = json.load(sys.stdin)
    for user in ("admin", "observer"):
        check(fixture, user)
