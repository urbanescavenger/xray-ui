"""小宇宙 API client + local token store.

Two modes:
  * direct (default): talk to https://api.xiaoyuzhoufm.com using the same app
    headers that ultrazg/xyz uses. This is needed on amd64 hosts because the
    published ultrazg/xyz image is arm64-only.
  * proxy: talk to a running ultrazg/xyz container (arm64 hosts / debugging).

Tokens are kept in DATA_DIR/token.json (mode 600). ultrazg is stateless too,
so the token handling is the same in both modes.
"""

from __future__ import annotations

import json
import os
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

UPSTREAM = "https://api.xiaoyuzhoufm.com"
APP_UA = "Xiaoyuzhou/2.57.1 (build:1576; iOS 17.4.1)"


class XyzError(Exception):
    pass


def _local_time() -> str:
    tz = timezone(timedelta(hours=8))
    return datetime.now(tz).isoformat(timespec="seconds")


def app_headers(token: str | None = None, refresh: str | None = None) -> dict[str, str]:
    headers = {
        "Host": "api.xiaoyuzhoufm.com",
        "User-Agent": APP_UA,
        "Market": "AppStore",
        "App-BuildNo": "1576",
        "OS": "ios",
        "Manufacturer": "Apple",
        "BundleID": "app.podcast.cosmos",
        "Connection": "keep-alive",
        "abtest-info": '{"old_user_discovery_feed":"enable"}',
        "Accept-Language": "zh-Hant-HK;q=1.0, zh-Hans-CN;q=0.9",
        "Model": "iPhone14,2",
        "app-permissions": "4",
        "Accept": "*/*",
        "Content-Type": "application/json",
        "App-Version": "2.57.1",
        "WifiConnected": "true",
        "OS-Version": "17.4.1",
        "x-custom-xiaoyuzhou-app-dev": "",
        "Local-Time": _local_time(),
        "Timezone": "Asia/Shanghai",
    }
    if token:
        headers["x-jike-access-token"] = token
    if refresh:
        headers["x-jike-refresh-token"] = refresh
    return headers


class XyzClient:
    def __init__(self, base: str, data_dir: str, mode: str = "direct",
                 upstream: str = UPSTREAM):
        self.mode = "proxy" if mode == "proxy" else "direct"
        self.base = base.rstrip("/")
        self.upstream = upstream.rstrip("/")
        self.data_dir = data_dir
        self.token_file = os.path.join(data_dir, "token.json")
        self._lock = threading.RLock()
        self._token = self._load_token()

    # ---------- token persistence ----------

    def _load_token(self) -> dict:
        try:
            with open(self.token_file, "r", encoding="utf-8") as f:
                data = json.load(f)
            if isinstance(data, dict):
                return data
        except (FileNotFoundError, ValueError, OSError):
            pass
        return {}

    def _save_token(self, token: dict) -> None:
        os.makedirs(self.data_dir, exist_ok=True)
        tmp = self.token_file + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(token, f, ensure_ascii=False)
        try:
            os.chmod(tmp, 0o600)
        except OSError:
            pass
        os.replace(tmp, self.token_file)
        self._token = token

    def logged_in(self) -> bool:
        return bool(self._token.get("access"))

    def logout(self) -> None:
        self._save_token({})

    # ---------- HTTP ----------

    def _http(self, method: str, url: str, payload, headers: dict[str, str],
              raw_body: bytes | None = None):
        """Return (status, json_body, response_headers)."""
        if raw_body is None and payload is not None:
            raw_body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        req = urllib.request.Request(url, data=raw_body, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                raw = resp.read().decode("utf-8", errors="replace")
                return resp.status, self._json(raw), resp.headers
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", errors="replace")
            return exc.code, self._json(raw), exc.headers
        except OSError as exc:
            raise XyzError(f"连接小宇宙失败: {exc}") from exc

    @staticmethod
    def _json(raw: str) -> dict:
        try:
            data = json.loads(raw)
            return data if isinstance(data, dict) else {"data": data}
        except ValueError:
            return {"raw": raw[:1000]}

    @staticmethod
    def _tokens_from(data: dict, headers) -> tuple[str, str]:
        nested = data.get("data") if isinstance(data.get("data"), dict) else {}

        def pick(name: str) -> str:
            return str(
                (headers.get(name) if headers else None)
                or data.get(name)
                or nested.get(name)
                or ""
            )

        return pick("x-jike-access-token"), pick("x-jike-refresh-token")

    # ---------- auth ----------

    def login(self, phone: str, verify_code: str, area_code: str = "+86") -> dict:
        if self.mode == "proxy":
            status, data, _ = self._http(
                "POST", self.base + "/login",
                {"mobilePhoneNumber": phone, "verifyCode": verify_code,
                 "areaCode": area_code or "+86"},
                {"Content-Type": "application/json"},
            )
            inner = data.get("data") if isinstance(data.get("data"), dict) else {}
            access = str(inner.get("x-jike-access-token") or "")
            refresh = str(inner.get("x-jike-refresh-token") or "")
            user = inner.get("data") if isinstance(inner.get("data"), dict) else {}
        else:
            status, data, headers = self._http(
                "POST", self.upstream + "/v1/auth/loginOrSignUpWithSMS",
                {"mobilePhoneNumber": phone, "verifyCode": verify_code,
                 "areaCode": area_code or "+86"},
                app_headers(),
            )
            access, refresh = self._tokens_from(data, headers)
            user = data.get("data") if isinstance(data.get("data"), dict) else {}
        if status != 200 or not access or not refresh:
            msg = data.get("msg") or data.get("error") or data.get("raw") or f"HTTP {status}"
            raise XyzError(f"登录失败: {msg}")
        self._save_token({"access": access, "refresh": refresh,
                          "saved_at": int(time.time())})
        return user

    def send_code(self, phone: str, area_code: str = "+86") -> None:
        if self.mode == "proxy":
            status, data, _ = self._http(
                "POST", self.base + "/sendCode",
                {"mobilePhoneNumber": phone, "areaCode": area_code or "+86"},
                {"Content-Type": "application/json"},
            )
        else:
            status, data, _ = self._http(
                "POST", self.upstream + "/v1/auth/sendCode",
                {"mobilePhoneNumber": phone, "areaCode": area_code or "+86"},
                app_headers(),
            )
        if status != 200 or data.get("code") not in (200, None):
            msg = data.get("msg") or data.get("error") or data.get("raw") or f"HTTP {status}"
            raise XyzError(
                f"发送验证码失败（官方有滑块验证）：{msg}。"
                "请直接在小宇宙 App 内获取验证码，再回来填。"
            )

    def _refresh(self) -> None:
        token = self._token
        if not token.get("refresh"):
            raise XyzError("尚未登录，请先登录")
        if self.mode == "proxy":
            status, data, _ = self._http(
                "POST", self.base + "/refresh_token",
                {"x-jike-access-token": token.get("access", ""),
                 "x-jike-refresh-token": token.get("refresh", "")},
                {"Content-Type": "application/json"},
            )
            inner = data.get("data") if isinstance(data.get("data"), dict) else {}
            access = str(inner.get("x-jike-access-token") or "")
            refresh = str(inner.get("x-jike-refresh-token") or "")
        else:
            # The upstream refresh endpoint has changed encoding over time.
            # Try the known variants before declaring the token dead.
            attempts = [
                ("application/x-www-form-urlencoded; charset=utf-8", b"null"),
                ("application/json", b"null"),
                ("application/json", b""),
            ]
            access = refresh = ""
            status = 0
            data: dict = {}
            for content_type, body in attempts:
                refresh_headers = app_headers(
                    token.get("access", ""), token.get("refresh", ""))
                refresh_headers["Content-Type"] = content_type
                status, data, resp_headers = self._http(
                    "POST", self.upstream + "/app_auth_tokens.refresh",
                    None, refresh_headers, raw_body=body,
                )
                access, refresh = self._tokens_from(data, resp_headers)
                if status == 200 and access and refresh:
                    break
            if not access or not refresh:
                msg = data.get("msg") or data.get("error") or f"HTTP {status}"
                sys.stderr.write(
                    f"token refresh failed: status={status} msg={msg} "
                    f"had_access={bool(access)} had_refresh={bool(refresh)}\n"
                )
        if status != 200 or not access or not refresh:
            self._save_token({})
            msg = data.get("msg") or data.get("error") or data.get("raw") or f"HTTP {status}"
            raise XyzError(f"刷新 token 失败，需要重新登录: {msg}")
        self._save_token({"access": access, "refresh": refresh,
                          "saved_at": int(time.time())})
        sys.stderr.write("token refreshed successfully\n")

    # ---------- API dispatch ----------

    def _dispatch(self, endpoint: str, payload: dict, token: str):
        """Return (status, body, response_headers)."""
        if self.mode == "proxy":
            status, data, headers = self._http(
                "POST", self.base + endpoint, payload,
                {"Content-Type": "application/json", "x-jike-access-token": token},
            )
            inner = data.get("data") if isinstance(data.get("data"), dict) else {}
            return status, inner, headers

        headers = app_headers(token)
        if endpoint == "/search":
            params = {
                "limit": "20",
                "sourcePageName": "4",
                "type": payload.get("type", "PODCAST"),
                "currentPageName": "4",
                "keyword": payload.get("keyword", ""),
            }
            if payload.get("loadMoreKey"):
                params["loadMoreKey"] = payload["loadMoreKey"]
            status, data, rh = self._http(
                "POST", self.upstream + "/v1/search/create", params, headers)
            return status, data, rh
        if endpoint == "/podcast_detail":
            pid = urllib.parse.quote(str(payload.get("pid", "")), safe="")
            status, data, rh = self._http(
                "GET", self.upstream + "/v1/podcast/get?pid=" + pid, None, headers)
            return status, data, rh
        if endpoint == "/episode_list":
            params = {
                "limit": "20",
                "pid": payload.get("pid", ""),
                "order": payload.get("order", "desc"),
            }
            if payload.get("loadMoreKey"):
                params["loadMoreKey"] = payload["loadMoreKey"]
            status, data, rh = self._http(
                "POST", self.upstream + "/v1/episode/list", params, headers)
            return status, data, rh
        if endpoint == "/private_media_get":
            eid = urllib.parse.quote(str(payload.get("eid", "")), safe="")
            status, data, rh = self._http(
                "GET", self.upstream + "/v1/private-media/get?dubbing=false&eid=" + eid,
                None, headers)
            return status, data, rh
        if endpoint == "/subscription":
            params = {
                "limit": "20",
                "sortOrder": "desc",
                "sortBy": "subscribedAt",
            }
            if payload.get("uid"):
                params["uid"] = payload["uid"]
            if payload.get("loadMoreKey"):
                params["loadMoreKey"] = payload["loadMoreKey"]
            status, data, rh = self._http(
                "POST", self.upstream + "/v1/subscription/list", params, headers)
            return status, data, rh
        raise XyzError(f"未知接口 {endpoint}")

    def call(self, path: str, payload: dict) -> dict:
        with self._lock:
            if not self.logged_in():
                raise XyzError("尚未登录：请先在网页里用手机验证码登录小宇宙")
            status, body, _ = self._dispatch(path, payload, self._token.get("access", ""))
            if status == 401:
                self._refresh()
                status, body, _ = self._dispatch(
                    path, payload, self._token.get("access", ""))
            if status != 200:
                msg = body.get("msg") or body.get("error") or body.get("raw") or f"HTTP {status}"
                raise XyzError(f"上游接口 {path} 失败: {msg}")
            return body if isinstance(body, dict) else {}

    # ---------- high level ----------

    def search_podcasts(self, keyword: str) -> list[dict]:
        body = self.call("/search", {"keyword": keyword, "type": "PODCAST"})
        items = body.get("data") or []
        return [x for x in items if isinstance(x, dict) and x.get("type") == "PODCAST"]

    def subscriptions(self, max_pages: int = 50) -> list[dict]:
        """The logged-in account's 小宇宙 subscriptions, newest first."""
        out: list[dict] = []
        load_more: dict | None = None
        seen: set[str] = set()
        for _ in range(max_pages):
            payload: dict = {}
            if load_more:
                payload["loadMoreKey"] = load_more
            body = self.call("/subscription", payload)
            items = body.get("data") or []
            if not isinstance(items, list):
                break
            added = 0
            for item in items:
                if not isinstance(item, dict):
                    continue
                pid = str(item.get("pid") or "")
                if pid and pid in seen:
                    continue
                if pid:
                    seen.add(pid)
                out.append(item)
                added += 1
            load_more = body.get("loadMoreKey") or body.get("loadNextKey")
            if not load_more or added == 0:
                break
        return out

    def podcast_detail(self, pid: str) -> dict:
        body = self.call("/podcast_detail", {"pid": pid})
        detail = body.get("data")
        return detail if isinstance(detail, dict) else {}

    def episodes(self, pid: str, max_pages: int = 200) -> list[dict]:
        out: list[dict] = []
        load_more: dict | None = None
        seen: set[str] = set()
        for _ in range(max_pages):
            payload: dict = {"pid": pid, "order": "desc"}
            if load_more:
                payload["loadMoreKey"] = load_more
            body = self.call("/episode_list", payload)
            items = body.get("data") or []
            if not isinstance(items, list):
                break
            added = 0
            for ep in items:
                if not isinstance(ep, dict):
                    continue
                eid = str(ep.get("eid") or "")
                if eid and eid in seen:
                    continue
                if eid:
                    seen.add(eid)
                out.append(ep)
                added += 1
            load_more = body.get("loadMoreKey") or body.get("loadNextKey")
            if not load_more or added == 0:
                break
        return out

    def private_media(self, eid: str) -> str | None:
        body = self.call("/private_media_get", {"eid": eid})
        inner = body.get("data") if isinstance(body.get("data"), dict) else {}
        url = inner.get("url") if isinstance(inner, dict) else None
        return str(url) if url else None
