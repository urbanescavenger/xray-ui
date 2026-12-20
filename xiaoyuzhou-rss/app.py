#!/usr/bin/env python3
"""小宇宙 -> RSS: a tiny zero-dependency web service.

Run:
    XYZ_BASE=http://xyz:23020 PUBLIC_BASE=https://pod.example.com python app.py

Routes:
    GET  /                       搜索页
    GET  /search?q=...           搜索结果
    GET  /api/search?query=...   iTunes 兼容 JSON（给 PinePods 之类用）
    GET  /feed/<pid>.xml         标准播客 RSS，AntennaPod 直接订阅
    GET  /login                  登录页
    POST /login                  短信验证码登录（验证码在小宇宙 App 内获取）
    POST /logout                 清除本地 token
    GET  /healthz                健康检查
"""

from __future__ import annotations

import base64
import hmac
import html
import json
import os
import re
import sys
import threading
import time
import traceback
import urllib.parse
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from xml.sax.saxutils import escape as xml_escape, quoteattr

from feeds import FeedStore, build_combined
from webclient import WebClient
from xyz import XyzClient, XyzError

PORT = int(os.environ.get("PORT", "8090"))
XYZ_MODE = os.environ.get("XYZ_MODE", "direct").strip().lower()
XYZ_BASE = os.environ.get("XYZ_BASE", "http://127.0.0.1:23020")
XYZ_UPSTREAM = os.environ.get("XYZ_UPSTREAM", "https://api.xiaoyuzhoufm.com")
DATA_DIR = os.environ.get("DATA_DIR", os.path.join(os.path.dirname(__file__), "data"))
PUBLIC_BASE = os.environ.get("PUBLIC_BASE", f"http://127.0.0.1:{PORT}").rstrip("/")
FEED_TTL = int(os.environ.get("FEED_TTL", "1800"))
COMBINED_PER_SHOW = int(os.environ.get("COMBINED_PER_SHOW", "10") or 10)
COMBINED_MAX_ITEMS = int(os.environ.get("COMBINED_MAX_ITEMS", "500") or 500)
# gPodder-compatible sync. Point AntennaPod's custom server at
# https://host<GPODDER_PATH> and use GPODDER_USER/GPODDER_PASSWORD.
GPODDER_PATH = os.environ.get("GPODDER_PATH", "/gpodder").rstrip("/")
GPODDER_USER = os.environ.get("GPODDER_USER", "").strip()
GPODDER_PASSWORD = os.environ.get("GPODDER_PASSWORD", "").strip()
UI_KEY = os.environ.get("UI_KEY", "").strip()

PID_RE = re.compile(r"^[0-9a-fA-F]{24}$")

if XYZ_MODE == "web":
    client = WebClient()
else:
    client = XyzClient(XYZ_BASE, DATA_DIR, mode=XYZ_MODE, upstream=XYZ_UPSTREAM)
store = FeedStore(client, DATA_DIR, PUBLIC_BASE, FEED_TTL,
                  merge_history=(XYZ_MODE == "web"))

SUBS_TTL = 300
_subs_lock = threading.Lock()
_subs_cache: dict = {"at": 0.0, "items": []}


def get_subscriptions(force: bool = False) -> list[dict]:
    with _subs_lock:
        if not force and time.time() - _subs_cache["at"] < SUBS_TTL:
            return list(_subs_cache["items"])
    items = client.subscriptions()
    with _subs_lock:
        _subs_cache["at"] = time.time()
        _subs_cache["items"] = list(items)
    return items


def _opml_entries() -> list[tuple[str, str]]:
    """Local subscriptions + the account's 小宇宙 subscriptions, deduplicated."""
    entries: dict[str, str] = {}
    for sub in load_local_subs():
        pid = str(sub.get("pid") or "")
        if PID_RE.match(pid):
            entries.setdefault(pid, str(sub.get("title") or pid))
    try:
        for item in get_subscriptions():
            pid = str(item.get("pid") or "")
            if PID_RE.match(pid):
                entries.setdefault(pid, str(item.get("title") or pid))
    except XyzError:
        pass
    return list(entries.items())


def _fmt_ts(ts: int | float | str | None) -> str:
    try:
        dt = datetime.fromtimestamp(int(ts or 0), timezone(timedelta(hours=8)))
        return dt.strftime("%Y-%m-%d %H:%M")
    except (TypeError, ValueError, OSError):
        return "-"


LOCAL_SUBS_FILE = os.path.join(DATA_DIR, "subscriptions.json")
_local_subs_lock = threading.Lock()


def load_local_subs() -> list[dict]:
    try:
        with _local_subs_lock, open(LOCAL_SUBS_FILE, "r", encoding="utf-8") as f:
            data = json.load(f)
        return [s for s in data if isinstance(s, dict) and PID_RE.match(str(s.get("pid") or ""))]
    except (FileNotFoundError, ValueError, OSError):
        return []


def _save_local_subs(items: list[dict]) -> None:
    os.makedirs(DATA_DIR, exist_ok=True)
    tmp = LOCAL_SUBS_FILE + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(items, f, ensure_ascii=False, indent=2)
    try:
        os.chmod(tmp, 0o600)
    except OSError:
        pass
    os.replace(tmp, LOCAL_SUBS_FILE)


def add_local_sub(pid: str, title: str, author: str = "", image: str = "") -> None:
    with _local_subs_lock:
        try:
            with open(LOCAL_SUBS_FILE, "r", encoding="utf-8") as f:
                items = json.load(f)
        except (FileNotFoundError, ValueError, OSError):
            items = []
        items = [s for s in items if isinstance(s, dict) and str(s.get("pid")) != pid]
        items.insert(0, {
            "pid": pid,
            "title": title or pid,
            "author": author,
            "image": image,
            "added_at": int(time.time()),
        })
        _save_local_subs(items)


def remove_local_sub(pid: str) -> None:
    with _local_subs_lock:
        items = load_local_subs_unlocked()
        items = [s for s in items if str(s.get("pid")) != pid]
        _save_local_subs(items)


def load_local_subs_unlocked() -> list[dict]:
    try:
        with open(LOCAL_SUBS_FILE, "r", encoding="utf-8") as f:
            data = json.load(f)
        return [s for s in data if isinstance(s, dict)]
    except (FileNotFoundError, ValueError, OSError):
        return []


def local_sub_pids() -> list[str]:
    return [str(s["pid"]) for s in load_local_subs()]


GPODDER_STATE_FILE = os.path.join(DATA_DIR, "gpodder.json")
EPISODES_STATE_FILE = os.path.join(DATA_DIR, "episodes.json")
_gpodder_lock = threading.RLock()
_episodes_lock = threading.RLock()
FEED_URL_RE = re.compile(r"^https?://[^/]+/feed/([0-9a-fA-F]{24})\.xml$")

EPISODE_ACTION_TYPES = {"play", "download", "delete", "new"}
EPISODE_FIELDS = ("podcast", "episode", "guid", "action", "timestamp",
                  "started", "position", "total", "device")
EPISODES_MAX_ACTIONS = 5000
MAX_REQUEST_BODY = 8 * 1024 * 1024


def _load_gpodder_unlocked() -> dict:
    try:
        with open(GPODDER_STATE_FILE, "r", encoding="utf-8") as f:
            data = json.load(f)
        if isinstance(data, dict):
            data.setdefault("devices", {})
            data.setdefault("opaque", [])
            return data
    except (FileNotFoundError, ValueError, OSError):
        pass
    return {"devices": {}, "opaque": []}


def _save_gpodder_unlocked(state: dict) -> None:
    os.makedirs(DATA_DIR, exist_ok=True)
    tmp = GPODDER_STATE_FILE + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(state, f, ensure_ascii=False, indent=2)
    try:
        os.chmod(tmp, 0o600)
    except OSError:
        pass
    os.replace(tmp, GPODDER_STATE_FILE)


def gpodder_current_urls() -> list[str]:
    urls = [f"{PUBLIC_BASE}/feed/{pid}.xml" for pid in local_sub_pids()]
    with _gpodder_lock:
        state = _load_gpodder_unlocked()
        for url in state.get("opaque") or []:
            if isinstance(url, str) and url not in urls:
                urls.append(url)
    return urls


def gpodder_apply(add_urls: list, remove_urls: list) -> None:
    """Apply AntennaPod's delta. 小宇宙 feed URLs become local subscriptions;
    anything else is stored verbatim so it is never lost."""
    with _gpodder_lock:
        state = _load_gpodder_unlocked()
        opaque = {u for u in (state.get("opaque") or []) if isinstance(u, str)}
        for raw in add_urls:
            url = str(raw or "").replace("%3A", ":").strip()
            match = FEED_URL_RE.match(url)
            if match:
                pid = match.group(1)
                if pid not in local_sub_pids():
                    title = pid
                    try:
                        detail = client.podcast_detail(pid)
                        title = str(detail.get("title") or pid)
                    except Exception:  # noqa: BLE001 - keep pid as fallback
                        pass
                    add_local_sub(pid, title)
                opaque.discard(url)
            elif url.startswith(("http://", "https://")):
                opaque.add(url)
        for raw in remove_urls:
            url = str(raw or "").replace("%3A", ":").strip()
            match = FEED_URL_RE.match(url)
            if match:
                remove_local_sub(match.group(1))
            else:
                opaque.discard(url)
        state["opaque"] = sorted(opaque)
        _save_gpodder_unlocked(state)


def _load_episodes_unlocked() -> dict:
    try:
        with open(EPISODES_STATE_FILE, "r", encoding="utf-8") as f:
            data = json.load(f)
        if isinstance(data, dict):
            if not isinstance(data.get("actions"), dict):
                data["actions"] = {}
            data["timestamp"] = int(data.get("timestamp") or 0)
            return data
    except (FileNotFoundError, ValueError, OSError, TypeError):
        pass
    return {"actions": {}, "timestamp": 0}


def _save_episodes_unlocked(state: dict) -> None:
    os.makedirs(DATA_DIR, exist_ok=True)
    tmp = EPISODES_STATE_FILE + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(state, f, ensure_ascii=False, indent=2)
    try:
        os.chmod(tmp, 0o600)
    except OSError:
        pass
    os.replace(tmp, EPISODES_STATE_FILE)


def gpodder_store_episode_actions(raw_actions: list) -> int:
    """Merge episode actions posted by a client (playback position, download,
    delete ...) and return the timestamp other devices should use as `since`.

    One row per (action, podcast, episode); a newer client timestamp replaces
    an older one, so a device that comes back after a long pause does not
    overwrite newer progress with a stale replay.
    """
    now = int(time.time())
    with _episodes_lock:
        state = _load_episodes_unlocked()
        store = state["actions"]
        ts = max(now, int(state.get("timestamp") or 0) + 1)
        for raw in raw_actions:
            if not isinstance(raw, dict):
                continue
            podcast = str(raw.get("podcast") or "").strip()
            episode = str(raw.get("episode") or "").strip()
            action = str(raw.get("action") or "").strip()
            if not podcast or not episode or action not in EPISODE_ACTION_TYPES:
                continue
            key = f"{action}\n{podcast}\n{episode}"
            item = {k: raw[k] for k in EPISODE_FIELDS if k in raw}
            item["podcast"] = podcast
            item["episode"] = episode
            item["action"] = action
            old = store.get(key)
            if isinstance(old, dict) and str(old.get("timestamp") or "") > str(
                    item.get("timestamp") or ""):
                continue  # stale client timestamp; keep the newer state
            item["_ts"] = ts
            store[key] = item
            ts += 1
        if len(store) > EPISODES_MAX_ACTIONS:
            ordered = sorted(store.items(),
                             key=lambda kv: int(kv[1].get("_ts") or 0))
            store = dict(ordered[-EPISODES_MAX_ACTIONS:])
        state["actions"] = store
        state["timestamp"] = max(ts - 1, now)
        _save_episodes_unlocked(state)
        return int(state["timestamp"])


def gpodder_episode_actions(since: int) -> tuple[list[dict], int]:
    """Return stored actions changed after `since` plus the current timestamp."""
    with _episodes_lock:
        state = _load_episodes_unlocked()
        actions = [
            {k: v for k, v in item.items() if k != "_ts"}
            for item in state["actions"].values()
            if isinstance(item, dict) and int(item.get("_ts") or 0) > since
        ]
        timestamp = int(state.get("timestamp") or 0)
    actions.sort(key=lambda a: str(a.get("timestamp") or ""))
    return actions, timestamp

STYLE = """
:root { color-scheme: light dark; --bg:#f6f7f9; --card:#fff; --fg:#1b1f24;
        --muted:#5b6470; --line:#e3e7ec; --accent:#1f6feb; }
@media (prefers-color-scheme: dark) {
  :root { --bg:#0f1115; --card:#171a20; --fg:#e6e9ee; --muted:#9aa4b2;
          --line:#262b33; --accent:#5b9dff; }
}
* { box-sizing: border-box; }
body { margin:0; background:var(--bg); color:var(--fg);
       font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC",
       "Microsoft YaHei",sans-serif; }
.wrap { max-width: 760px; margin: 0 auto; padding: 24px 16px 64px; }
h1 { font-size: 22px; margin: 0 0 4px; }
.sub { color: var(--muted); margin: 0 0 20px; font-size: 13px; }
.card { background:var(--card); border:1px solid var(--line); border-radius:12px;
        padding:16px; margin:12px 0; }
form.search { display:flex; gap:8px; }
input[type=text], input[type=tel] { flex:1; padding:10px 12px; font-size:15px;
        border:1px solid var(--line); border-radius:8px; background:var(--bg);
        color:var(--fg); min-width:0; }
button { padding:10px 16px; font-size:15px; border:0; border-radius:8px;
         background:var(--accent); color:#fff; cursor:pointer; }
button.secondary { background:transparent; color:var(--muted);
         border:1px solid var(--line); }
a { color:var(--accent); text-decoration:none; }
.muted { color:var(--muted); font-size:13px; }
.row { display:flex; gap:12px; align-items:flex-start; }
.cover { width:56px; height:56px; border-radius:8px; object-fit:cover;
         background:var(--line); flex:none; }
.grow { flex:1; min-width:0; }
.title { font-weight:600; margin:0 0 2px; }
.feed { margin-top:8px; display:flex; gap:6px; }
.feed input { font-size:12px; padding:7px 8px; }
.notice { border-left:3px solid var(--accent); padding:8px 12px;
          background:var(--card); border-radius:6px; }
.err { border-left:3px solid #d9534f; }
code { background:var(--bg); padding:2px 5px; border-radius:4px; font-size:13px; }
"""


def esc(value: object) -> str:
    return html.escape(str(value or ""), quote=True)


def page(title: str, body: str) -> bytes:
    return (
        "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">"
        "<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">"
        f"<title>{esc(title)}</title><style>{STYLE}</style></head><body>"
        f"<div class=\"wrap\">{body}</div></body></html>"
    ).encode("utf-8")


class Handler(BaseHTTPRequestHandler):
    server_version = "xiaoyuzhou-rss/1.0"
    protocol_version = "HTTP/1.1"

    # ---------- helpers ----------

    def log_message(self, fmt: str, *args) -> None:
        sys.stderr.write("%s %s\n" % (time.strftime("%Y-%m-%d %H:%M:%S"), fmt % args))

    def _url(self) -> urllib.parse.ParseResult:
        return urllib.parse.urlparse(self.path)

    def _query(self) -> dict[str, list[str]]:
        return urllib.parse.parse_qs(self._url().query, keep_blank_values=True)

    def _key_ok(self, qs: dict[str, list[str]]) -> bool:
        if not UI_KEY:
            return True
        if (qs.get("key") or [""])[0] == UI_KEY:
            self._set_key_cookie = True
            return True
        raw = self.headers.get("Cookie") or ""
        for part in raw.split(";"):
            name, _, value = part.strip().partition("=")
            if name == "xyz_ui_key" and value == UI_KEY:
                return True
        return False

    def _send(self, status: int, body: bytes, ctype: str = "text/html; charset=utf-8",
              cache: str = "no-store", filename: str | None = None,
              extra: dict[str, str] | None = None) -> None:
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", cache)
        if filename:
            self.send_header("Content-Disposition", f'attachment; filename="{filename}"')
        if getattr(self, "_set_key_cookie", False) and UI_KEY:
            self.send_header(
                "Set-Cookie",
                f"xyz_ui_key={UI_KEY}; Path=/; Max-Age=2592000; HttpOnly; SameSite=Lax",
            )
        if extra:
            for name, value in extra.items():
                self.send_header(name, value)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _send_json(self, status: int, payload, extra: dict[str, str] | None = None) -> None:
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self._send(status, body, "application/json; charset=utf-8",
                   cache="no-store", extra=extra)

    def _text(self, status: int, text: str) -> None:
        self._send(status, (text + "\n").encode("utf-8"), "text/plain; charset=utf-8")

    def _key_qs(self, qs: dict[str, list[str]]) -> str:
        if not UI_KEY:
            return ""
        # Only put the key in links when this request actually proved it.
        # Never leak UI_KEY to an anonymous visitor.
        if not self._key_ok(qs):
            return ""
        return "?key=" + urllib.parse.quote(UI_KEY)

    # ---------- GET ----------

    def do_GET(self) -> None:  # noqa: N802
        self._set_key_cookie = False
        try:
            parsed = self._url()
            path = parsed.path
            qs = self._query()
            if GPODDER_PATH and (path == GPODDER_PATH or
                                 path.startswith(GPODDER_PATH + "/")):
                return self._gpodder("GET", path[len(GPODDER_PATH):] or "/", qs)
            if path in ("/", ""):
                return self._landing(qs)
            if path == "/search":
                return self._search_page(qs)
            if path == "/manage":
                if not self._key_ok(qs):
                    return self._unlock_page(path)
                return self._manage_page(qs)
            if path == "/opml":
                if not self._key_ok(qs):
                    return self._unlock_page(path)
                return self._opml(qs)
            if path == "/api/search":
                return self._api_search(qs)
            if path == "/login":
                if not self._key_ok(qs):
                    return self._unlock_page(path)
                return self._login_page(qs)
            if path in ("/feed/all.xml", "/feed/combined.xml"):
                return self._combined_feed(qs)
            if path == "/logout":
                return self._text(405, "请用 POST 退出登录")
            if path == "/healthz":
                return self._send(200, json.dumps(
                    {"ok": True, "mode": XYZ_MODE,
                     "logged_in": client.logged_in()}).encode(),
                    "application/json")
            if path == "/favicon.ico":
                self.send_response(204)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            match = re.fullmatch(r"/feed/([0-9a-fA-F]{24})\.xml", path)
            if match:
                return self._feed(match.group(1), qs)
            return self._text(404, "not found")
        except BrokenPipeError:
            pass
        except Exception:  # noqa: BLE001
            traceback.print_exc()
            try:
                self._text(500, "internal error")
            except Exception:  # noqa: BLE001
                pass

    def do_HEAD(self) -> None:  # noqa: N802
        return self.do_GET()

    def _landing(self, qs: dict[str, list[str]]) -> None:
        key_qs = self._key_qs(qs)
        web_mode = XYZ_MODE == "web"
        logged = client.logged_in()
        if web_mode:
            status = "<span style=\"color:#2da44e\">免登录网页模式</span>"
            nav = (f'<a href="/manage{key_qs}">管理订阅</a>'
                   ' &nbsp;·&nbsp; <a href="/healthz">health</a>')
            add_card = f"""
            <div class="card">
              <form class="search" method="post" action="/add{key_qs}">
                <input type="text" name="url"
                       placeholder="粘贴小宇宙节目链接或 24 位 ID" autofocus>
                <button type="submit">添加</button>
              </form>
              <p class="muted" style="margin:10px 0 0">
                在官方小宇宙 App 里搜索节目，复制分享链接（形如
                <code>https://www.xiaoyuzhoufm.com/podcast/&lt;pid&gt;</code>），粘到这里。
              </p>
            </div>"""
            search_placeholder = "搜索我的订阅（标题/作者）"
            note = ("免登录模式只抓公开页面：每次更新最新约 15 集，已有历史保留。"
                    "在 AntennaPod 里用 gPodder 同步或直接订阅 feed。")
        else:
            status = ("<span style=\"color:#2da44e\">已登录小宇宙</span>"
                      if logged else
                      "<span style=\"color:#d9534f\">尚未登录</span>")
            nav = (f'<a href="/manage{key_qs}">管理订阅</a>'
                   f' &nbsp;·&nbsp; <a href="/login{key_qs}">登录 / 换号</a>'
                   ' &nbsp;·&nbsp; <a href="/healthz">health</a>')
            add_card = ""
            search_placeholder = "搜索播客，例如：正文三台"
            note = ("拿到订阅地址后，在 AntennaPod 里「添加播客 → 通过 URL 添加」。<br>"
                    "合并订阅（把已生成的节目合成一个 feed）："
                    '<a href="/feed/all.xml">/feed/all.xml</a>')

        body = f"""
        <h1>小宇宙 → RSS</h1>
        <p class="sub">在线生成标准播客 RSS，给 AntennaPod 订阅。</p>
        <div class="card">
          <div class="row" style="justify-content:space-between;align-items:center">
            <div class="muted">状态：{status}</div>
            <div>{nav}</div>
          </div>
        </div>
        {add_card}
        <div class="card">
          <form class="search" action="/search" method="get">
            {f'<input type="hidden" name="key" value="{esc(UI_KEY)}">' if key_qs else ''}
            <input type="text" name="q" placeholder="{esc(search_placeholder)}">
            <button type="submit">搜索</button>
          </form>
          <p class="muted" style="margin:10px 0 0">{note}</p>
        </div>
        """
        self._send(200, page("小宇宙 → RSS", body))

    def _search_page(self, qs: dict[str, list[str]]) -> None:
        q = (qs.get("q") or [""])[0].strip()
        key_qs = self._key_qs(qs)
        if XYZ_MODE == "web":
            return self._local_search_page(q, qs)
        if not q:
            return self._send(200, page("小宇宙 → RSS", f"""
                <h1>搜索</h1>
                <div class="card"><a href="/{key_qs}">返回首页</a></div>"""))
        try:
            results = client.search_podcasts(q)
        except XyzError as exc:
            return self._send(
                200,
                page("搜索失败", f"""
                <h1>搜索失败</h1>
                <div class="card notice err">{esc(exc)}</div>
                <div class="card"><a href="/login{key_qs}">去登录</a> ·
                <a href="/{key_qs}">返回首页</a></div>"""),
            )
        cards = []
        subscribed = {str(s.get("pid")) for s in load_local_subs()}
        for item in results:
            pid = str(item.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            image = (item.get("image") or {}).get("picUrl") or ""
            title = item.get("title") or pid
            author = item.get("author") or ""
            count = item.get("episodeCount") or ""
            feed_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
            img = f'<img class="cover" src="{esc(image)}" alt="">' if image else '<div class="cover"></div>'
            hidden = (
                f'<input type="hidden" name="pid" value="{esc(pid)}">'
                f'<input type="hidden" name="title" value="{esc(title)}">'
                f'<input type="hidden" name="author" value="{esc(author)}">'
                f'<input type="hidden" name="image" value="{esc(image)}">'
                f'<input type="hidden" name="q" value="{esc(q)}">'
            )
            if pid in subscribed:
                sub_button = (
                    f'<form method="post" action="/unsubscribe{key_qs}" style="margin:0">'
                    f'{hidden}<button class="secondary" type="submit">已订阅 · 取消</button></form>'
                )
            else:
                sub_button = (
                    f'<form method="post" action="/subscribe{key_qs}" style="margin:0">'
                    f'{hidden}<button type="submit">订阅</button></form>'
                )
            cards.append(f"""
            <div class="card">
              <div class="row">
                {img}
                <div class="grow">
                  <div class="title">{esc(title)}</div>
                  <div class="muted">{esc(author)} · {esc(count)} 集</div>
                  <div class="feed">
                    <input type="text" readonly value="{esc(feed_url)}"
                           onclick="this.select()">
                    <button class="secondary" onclick="navigator.clipboard.writeText(this.previousElementSibling.value);this.textContent='已复制'">复制</button>
                  </div>
                  <div class="muted" style="margin-top:6px">
                    <a href="{esc(feed_url)}">打开 RSS</a> ·
                    <a href="https://www.xiaoyuzhoufm.com/podcast/{esc(pid)}" target="_blank" rel="noreferrer">在小宇宙查看</a>
                  </div>
                  <div class="feed" style="margin-top:8px">{sub_button}</div>
                </div>
              </div>
            </div>""")
        if not cards:
            cards.append('<div class="card">没有找到节目。</div>')
        body = f"""
        <h1>搜索结果</h1>
        <p class="sub">关键词：{esc(q)}</p>
        <div class="card">
          <form class="search" action="/search" method="get">
            {f'<input type="hidden" name="key" value="{esc(UI_KEY)}">' if key_qs else ''}
            <input type="text" name="q" value="{esc(q)}">
            <button type="submit">搜索</button>
          </form>
        </div>
        {''.join(cards)}
        <p><a href="/{key_qs}">← 返回首页</a>
        {f' · <a href="/manage{key_qs}">管理订阅</a>' if key_qs else ''}</p>"""
        self._send(200, page(f"搜索：{q}", body))

    def _local_search_page(self, q: str, qs: dict[str, list[str]]) -> None:
        key_qs = self._key_qs(qs)
        subs = load_local_subs()
        ql = q.casefold()
        if ql:
            subs = [s for s in subs
                    if ql in f"{s.get('title') or ''} {s.get('author') or ''}".casefold()]
        cached = {str(m.get("pid")): m for m in store.list_cached()}
        cards = []
        for sub in subs:
            pid = str(sub.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            title = sub.get("title") or pid
            author = sub.get("author") or ""
            image = sub.get("image") or ""
            feed_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
            meta = cached.get(pid)
            count = f"{meta.get('items') or 0} 集" if meta else "未生成"
            img = (f'<img class="cover" src="{esc(image)}" alt="">' if image
                   else '<div class="cover"></div>')
            cards.append(f"""
            <div class="card">
              <div class="row">
                {img}
                <div class="grow">
                  <div class="title">{esc(title)}</div>
                  <div class="muted">{esc(author)} · {esc(count)}</div>
                  <div class="feed">
                    <input type="text" readonly value="{esc(feed_url)}"
                           onclick="this.select()">
                    <button class="secondary" onclick="navigator.clipboard.writeText(this.previousElementSibling.value);this.textContent='已复制'">复制</button>
                  </div>
                  <div class="muted" style="margin-top:6px">
                    <a href="{esc(feed_url)}">打开 RSS</a> ·
                    <a href="https://www.xiaoyuzhoufm.com/podcast/{esc(pid)}" target="_blank" rel="noreferrer">在小宇宙查看</a>
                  </div>
                  <div class="feed" style="margin-top:8px">
                    <form method="post" action="/unsubscribe{key_qs}" style="margin:0">
                      <input type="hidden" name="pid" value="{esc(pid)}">
                      <input type="hidden" name="q" value="{esc(q)}">
                      <button class="secondary" type="submit">取消订阅</button>
                    </form>
                  </div>
                </div>
              </div>
            </div>""")
        if not cards:
            cards.append('<div class="card">没有匹配的订阅。可以在下面粘贴小宇宙链接添加。</div>')
        body = f"""
        <h1>我的订阅</h1>
        <p class="sub">{f'关键词：{esc(q)} · ' if q else ''}共 {len(subs)} 个</p>
        <div class="card">
          <form class="search" method="post" action="/add{key_qs}">
            <input type="text" name="url" placeholder="粘贴小宇宙节目链接或 24 位 ID">
            <button type="submit">添加</button>
          </form>
        </div>
        <div class="card">
          <form class="search" action="/search" method="get">
            {f'<input type="hidden" name="key" value="{esc(UI_KEY)}">' if key_qs else ''}
            <input type="text" name="q" value="{esc(q)}" placeholder="搜索我的订阅">
            <button type="submit">搜索</button>
          </form>
        </div>
        {''.join(cards)}
        <p><a href="/{key_qs}">← 返回首页</a>
        {f' · <a href="/manage{key_qs}">管理订阅</a>' if key_qs else ''}</p>"""
        self._send(200, page("我的订阅", body))

    def _api_search(self, qs: dict[str, list[str]]) -> None:
        q = (qs.get("query") or qs.get("q") or [""])[0].strip()
        if not q:
            return self._send(400, b'{"error":"missing query"}', "application/json")
        if XYZ_MODE == "web":
            ql = q.casefold()
            results = []
            for sub in load_local_subs():
                title = str(sub.get("title") or "")
                author = str(sub.get("author") or "")
                if ql and ql not in f"{title} {author}".casefold():
                    continue
                pid = str(sub.get("pid") or "")
                if not PID_RE.match(pid):
                    continue
                results.append({
                    "collectionId": pid,
                    "trackId": pid,
                    "collectionName": title or pid,
                    "trackName": title or pid,
                    "artistName": author,
                    "feedUrl": f"{PUBLIC_BASE}/feed/{pid}.xml",
                    "artworkUrl100": sub.get("image") or "",
                    "primaryGenreName": "播客",
                    "trackCount": 0,
                })
            payload = {"resultCount": len(results), "results": results}
            self._send(200, json.dumps(payload, ensure_ascii=False).encode("utf-8"),
                       "application/json")
            return
        try:
            items = client.search_podcasts(q)
        except XyzError as exc:
            return self._send(502, json.dumps({"error": str(exc)}).encode(), "application/json")
        results = []
        for item in items:
            pid = str(item.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            title = str(item.get("title") or pid)
            image = (item.get("image") or {}).get("picUrl") or ""
            results.append({
                "collectionId": pid,
                "trackId": pid,
                "collectionName": title,
                "trackName": title,
                "artistName": str(item.get("author") or ""),
                "feedUrl": f"{PUBLIC_BASE}/feed/{pid}.xml",
                "artworkUrl100": image,
                "primaryGenreName": "播客",
                "trackCount": item.get("episodeCount") or 0,
            })
        payload = {"resultCount": len(results), "results": results}
        self._send(200, json.dumps(payload, ensure_ascii=False).encode("utf-8"),
                   "application/json")

    # ---------- gPodder sync (AntennaPod: Settings -> Synchronization) ----------

    def _read_body(self) -> bytes:
        """Read the request body exactly once and drain the socket.

        The body must always be consumed before responding: anything left in a
        keep-alive connection is parsed by the stdlib as the next request line,
        which used to make AntennaPod syncs fail with 501 Unsupported method.
        Only the first MAX_REQUEST_BODY bytes are kept; the rest is discarded.
        """
        cached = getattr(self, "_raw_body", None)
        if cached is not None:
            return cached
        te = (self.headers.get("Transfer-Encoding") or "").lower()
        if "chunked" in te:
            parts: list[bytes] = []
            kept = 0
            while True:
                line = self.rfile.readline(65536).strip()
                if not line:
                    break
                try:
                    size = int(line.split(b";", 1)[0], 16)
                except ValueError:
                    break
                if size <= 0:
                    # Consume optional trailer headers up to the blank line.
                    while self.rfile.readline(65536) not in (b"\r\n", b"\n", b""):
                        pass
                    break
                data = self.rfile.read(size)
                self.rfile.read(2)  # trailing CRLF of the chunk
                if kept < MAX_REQUEST_BODY:
                    data = data[:MAX_REQUEST_BODY - kept]
                    parts.append(data)
                    kept += len(data)
            self._raw_body = b"".join(parts)
            return self._raw_body
        try:
            length = int(self.headers.get("Content-Length") or 0)
        except ValueError:
            length = 0
        if length <= 0:
            self._raw_body = b""
            return self._raw_body
        keep = self.rfile.read(min(length, MAX_REQUEST_BODY))
        remaining = length - len(keep)
        while remaining > 0:
            chunk = self.rfile.read(min(65536, remaining))
            if not chunk:
                break
            remaining -= len(chunk)
        self._raw_body = keep
        return self._raw_body

    def _read_json_value(self):
        raw = self._read_body()
        if not raw:
            return None
        try:
            return json.loads(raw)
        except ValueError:
            return None

    def _read_json(self) -> dict:
        data = self._read_json_value()
        return data if isinstance(data, dict) else {}

    def _basic_ok(self, user: str) -> bool:
        if not GPODDER_USER or not GPODDER_PASSWORD or user != GPODDER_USER:
            return False
        auth = self.headers.get("Authorization") or ""
        if not auth.lower().startswith("basic "):
            return False
        try:
            decoded = base64.b64decode(auth.split(None, 1)[1]).decode("utf-8")
        except (ValueError, IndexError):
            return False
        got_user, _, got_pass = decoded.partition(":")
        return (hmac.compare_digest(got_user, GPODDER_USER)
                and hmac.compare_digest(got_pass, GPODDER_PASSWORD))

    def _gpodder(self, method: str, rest: str, qs: dict[str, list[str]]) -> None:
        now = int(time.time())

        match = re.fullmatch(r"/api/2/auth/([^/]+)/login\.json", rest)
        if match:
            if method != "POST":
                return self._text(405, "method not allowed")
            user = urllib.parse.unquote(match.group(1))
            if self._basic_ok(user):
                return self._send_json(200, {})
            return self._send_json(
                401, {"error": "unauthorized"},
                {"WWW-Authenticate": 'Basic realm="gpodder"'},
            )

        match = re.fullmatch(r"/api/2/devices/([^/]+)\.json", rest)
        if match and method == "GET":
            user = urllib.parse.unquote(match.group(1))
            if user != GPODDER_USER:
                return self._text(404, "unknown user")
            with _gpodder_lock:
                state = _load_gpodder_unlocked()
                devices = []
                for key, dev in (state.get("devices") or {}).items():
                    if not isinstance(dev, dict):
                        continue
                    dev_user, _, dev_id = key.partition("/")
                    if dev_user == user:
                        devices.append({
                            "id": dev_id,
                            "caption": dev.get("caption") or dev_id,
                            "type": dev.get("type") or "other",
                            "subscriptions": 0,
                        })
            return self._send_json(200, devices)

        match = re.fullmatch(r"/api/2/devices/([^/]+)/([^/]+)\.json", rest)
        if match and method == "POST":
            user = urllib.parse.unquote(match.group(1))
            device = urllib.parse.unquote(match.group(2))
            if user != GPODDER_USER:
                return self._text(404, "unknown user")
            body = self._read_json()
            key = f"{user}/{device}"
            with _gpodder_lock:
                state = _load_gpodder_unlocked()
                dev = state["devices"].get(key)
                if not isinstance(dev, dict):
                    dev = {}
                dev["caption"] = body.get("caption") or dev.get("caption") or device
                dev["type"] = body.get("type") or dev.get("type") or "other"
                dev.setdefault("adds", [])
                dev.setdefault("timestamp", now)
                state["devices"][key] = dev
                _save_gpodder_unlocked(state)
            return self._send_json(200, {})

        match = re.fullmatch(r"/api/2/subscriptions/([^/]+)/([^/]+)\.json", rest)
        if match:
            user = urllib.parse.unquote(match.group(1))
            device = urllib.parse.unquote(match.group(2))
            if user != GPODDER_USER:
                return self._text(404, "unknown user")
            key = f"{user}/{device}"

            if method == "POST":
                body = self._read_json()
                add = body.get("add") or []
                remove = body.get("remove") or []
                if not isinstance(add, list):
                    add = []
                if not isinstance(remove, list):
                    remove = []
                gpodder_apply(add, remove)
                current = gpodder_current_urls()
                with _gpodder_lock:
                    state = _load_gpodder_unlocked()
                    dev = state["devices"].get(key)
                    if not isinstance(dev, dict):
                        dev = {}
                    ts = max(now, int(dev.get("timestamp") or 0) + 1)
                    dev.update({
                        "adds": current,
                        "timestamp": ts,
                        "caption": dev.get("caption") or device,
                        "type": dev.get("type") or "other",
                    })
                    state["devices"][key] = dev
                    _save_gpodder_unlocked(state)
                return self._send_json(200, {"timestamp": ts, "update_urls": []})

            if method == "GET":
                try:
                    since = int((qs.get("since") or ["0"])[0] or 0)
                except ValueError:
                    since = 0
                current = gpodder_current_urls()
                with _gpodder_lock:
                    state = _load_gpodder_unlocked()
                    dev = state["devices"].get(key)
                    if not isinstance(dev, dict):
                        dev = None
                    old = set(dev.get("adds") or []) if dev else set()
                    if since <= 0 or dev is None:
                        add, remove = current, []
                    else:
                        add = [u for u in current if u not in old]
                        remove = [u for u in old if u not in current]
                    ts = max(now, int((dev or {}).get("timestamp") or 0) + 1)
                    state["devices"][key] = {
                        "adds": current,
                        "timestamp": ts,
                        "caption": (dev or {}).get("caption") or device,
                        "type": (dev or {}).get("type") or "other",
                    }
                    _save_gpodder_unlocked(state)
                return self._send_json(200, {
                    "add": add, "remove": remove, "timestamp": ts,
                })

        match = re.fullmatch(r"/api/2/episodes/([^/]+)\.json", rest)
        if match:
            user = urllib.parse.unquote(match.group(1))
            if user != GPODDER_USER:
                return self._text(404, "unknown user")
            if method == "GET":
                try:
                    since = int((qs.get("since") or ["0"])[0] or 0)
                except ValueError:
                    since = 0
                actions, timestamp = gpodder_episode_actions(since)
                return self._send_json(200, {
                    "actions": actions, "timestamp": timestamp,
                })
            if method == "POST":
                body = self._read_json_value()
                if isinstance(body, list):
                    posted = body
                elif isinstance(body, dict):
                    posted = [body]
                else:
                    posted = []
                timestamp = gpodder_store_episode_actions(posted)
                return self._send_json(
                    200, {"timestamp": timestamp, "update_urls": []})

        return self._text(404, "not found")

    def _unlock_page(self, path: str) -> None:
        body = f"""
        <h1>需要访问口令</h1>
        <p class="sub">这个页面需要 UI_KEY 口令，搜索页则可以直接用。</p>
        <div class="card">
          <form method="get" action="{esc(path)}">
            <p><input type="password" name="key" placeholder="访问口令"
                      style="width:100%" autofocus required></p>
            <button type="submit">进入</button>
          </form>
        </div>
        <p class="muted">口令在 158 的
          <code>/etc/docker-stacks/xiaoyuzhou-rss/.env</code> 的 <code>UI_KEY</code>。</p>
        <p><a href="/">← 返回首页</a></p>"""
        self._send(200, page("需要访问口令", body))

    def _login_page(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        key_qs = self._key_qs(qs)
        if XYZ_MODE == "web":
            body = f"""
            <h1>免登录模式</h1>
            <div class="card notice">
              当前是免登录网页模式：抓公开页面生成 feed，不需要也不能登录小宇宙账号。
              <br>添加节目请回首页粘贴链接/ID。
            </div>
            <p><a href="/{key_qs}">← 返回首页</a></p>"""
            return self._send(200, page("免登录模式", body))
        hidden = f'<input type="hidden" name="key" value="{esc(UI_KEY)}">' if UI_KEY else ""
        state = "已登录" if client.logged_in() else "未登录"
        body = f"""
        <h1>登录小宇宙</h1>
        <p class="sub">当前：{state}</p>
        <div class="card notice">
          验证码要<b>在小宇宙 App 里获取</b>：App → 我的 → 设置/账号 → 手机号登录，
          收到短信后把 6 位验证码填到这里。本服务不代发短信（官方已加滑块验证）。
        </div>
        <div class="card">
          <form method="post" action="/login{key_qs}">
            {hidden}
            <p><input type="tel" name="phone" placeholder="手机号，例如 13800138000"
                      style="width:100%" required></p>
            <p><input type="text" name="code" placeholder="短信验证码"
                      style="width:100%" required></p>
            <p><input type="text" name="area" value="+86" style="width:120px"></p>
            <button type="submit">登录</button>
          </form>
        </div>
        <p class="muted">第三方登录可能触发小宇宙风控，请自行判断风险。</p>
        <p><a href="/{key_qs}">← 返回首页</a></p>"""
        self._send(200, page("登录小宇宙", body))

    def _manage_page(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        key_qs = self._key_qs(qs)
        subs: list[dict] = []
        subs_err = ""
        try:
            subs = get_subscriptions()
        except XyzError as exc:
            subs_err = str(exc)

        sub_rows = []
        for item in subs:
            pid = str(item.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            title = item.get("title") or pid
            author = item.get("author") or ""
            count = item.get("episodeCount") or ""
            image = (item.get("image") or {}).get("picUrl") or ""
            feed_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
            img = (f'<img class="cover" src="{esc(image)}" alt="">' if image
                   else '<div class="cover"></div>')
            sub_rows.append(f"""
            <div class="card">
              <div class="row">
                {img}
                <div class="grow">
                  <div class="title">{esc(title)}</div>
                  <div class="muted">{esc(author)} · {esc(count)} 集</div>
                  <div class="feed">
                    <input type="text" readonly value="{esc(feed_url)}"
                           onclick="this.select()">
                    <button class="secondary" onclick="navigator.clipboard.writeText(this.previousElementSibling.value);this.textContent='已复制'">复制</button>
                  </div>
                  <div class="muted" style="margin-top:6px">
                    <a href="{esc(feed_url)}">打开 RSS</a> ·
                    <a href="https://www.xiaoyuzhoufm.com/podcast/{esc(pid)}" target="_blank" rel="noreferrer">在小宇宙查看</a>
                  </div>
                </div>
              </div>
            </div>""")
        if subs_err:
            sub_rows.append(f'<div class="card notice err">{esc(subs_err)}</div>')
        elif not sub_rows:
            sub_rows.append('<div class="card">小宇宙账号里没有订阅。</div>')

        cached = store.list_cached()
        cache_rows = []
        for meta in cached:
            pid = str(meta.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            title = meta.get("title") or pid
            items = meta.get("items") or 0
            skipped = meta.get("skipped") or 0
            stamp = _fmt_ts(meta.get("generated_at"))
            badge = '<span style="color:#d9534f">stale</span>' if meta.get("stale") else ""
            cache_rows.append(f"""
            <div class="card">
              <div class="row" style="justify-content:space-between;align-items:center">
                <div class="grow">
                  <div class="title">{esc(title)}</div>
                  <div class="muted">{items} 集 · 生成于 {esc(stamp)} {badge}</div>
                </div>
                <div style="display:flex;gap:6px;flex:none">
                  <form method="post" action="/manage/refresh{key_qs}" style="margin:0">
                    <input type="hidden" name="pid" value="{esc(pid)}">
                    <button class="secondary" type="submit">刷新</button>
                  </form>
                  <form method="post" action="/manage/delete{key_qs}" style="margin:0">
                    <input type="hidden" name="pid" value="{esc(pid)}">
                    <button class="secondary" type="submit">删除</button>
                  </form>
                </div>
              </div>
              <div class="muted"><a href="/feed/{esc(pid)}.xml">/feed/{esc(pid)}.xml</a>
                {f' · 跳过付费 {esc(skipped)} 集' if skipped else ''}</div>
            </div>""")
        if not cache_rows:
            cache_rows.append('<div class="card">还没有生成过 feed。去搜索页选一个节目，打开一次订阅地址即可。</div>')

        local_subs = load_local_subs()
        cached_by_pid = {str(m.get("pid")): m for m in cached}
        local_rows = []
        for sub in local_subs:
            pid = str(sub.get("pid") or "")
            if not PID_RE.match(pid):
                continue
            title = sub.get("title") or pid
            author = sub.get("author") or ""
            feed_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
            meta = cached_by_pid.get(pid)
            if meta:
                state = f"{meta.get('items') or 0} 集 · 生成于 {_fmt_ts(meta.get('generated_at'))}"
            else:
                state = "未生成（点刷新）"
            local_rows.append(f"""
            <div class="card">
              <div class="row" style="justify-content:space-between;align-items:center">
                <div class="grow">
                  <div class="title">{esc(title)}</div>
                  <div class="muted">{esc(author)} · {esc(state)}</div>
                  <div class="muted"><a href="{esc(feed_url)}">{esc(feed_url)}</a></div>
                </div>
                <div style="display:flex;gap:6px;flex:none">
                  <form method="post" action="/manage/refresh{key_qs}" style="margin:0">
                    <input type="hidden" name="pid" value="{esc(pid)}">
                    <button class="secondary" type="submit">刷新</button>
                  </form>
                  <form method="post" action="/unsubscribe{key_qs}" style="margin:0">
                    <input type="hidden" name="pid" value="{esc(pid)}">
                    <input type="hidden" name="next" value="/manage">
                    <button class="secondary" type="submit">取消订阅</button>
                  </form>
                </div>
              </div>
            </div>""")
        if not local_rows:
            local_rows.append('<div class="card">还没有本地订阅。去搜索页点「订阅」即可。</div>')

        body = f"""
        <h1>管理订阅</h1>
        <p class="sub">这里列出你小宇宙账号的订阅，以及本地已经生成过的 feed。打开过一次 RSS 的节目都会出现在下面。</p>
        <div class="card">
          <a href="/{key_qs}">← 搜索</a> ·
          <a href="/opml{key_qs}">导出 OPML（{len(_opml_entries())} 个）</a> ·
          <a href="/feed/all.xml">合并订阅 feed</a> ·
          <a href="https://www.xiaoyuzhoufm.com" target="_blank" rel="noreferrer">打开小宇宙</a>
        </div>
        <h2 style="font-size:17px;margin:24px 0 8px">本地订阅（{len(local_subs)}）</h2>
        {''.join(local_rows)}
        <h2 style="font-size:17px;margin:24px 0 8px">我的小宇宙订阅（{len(subs)}）</h2>
        {''.join(sub_rows)}
        <h2 style="font-size:17px;margin:24px 0 8px">已生成的 feed（{len(cached)}）</h2>
        {''.join(cache_rows)}
        """
        self._send(200, page("管理订阅", body))

    def _opml(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        entries = _opml_entries()
        lines = ['<?xml version="1.0" encoding="UTF-8"?>',
                 '<opml version="2.0">',
                 f'<head><title>小宇宙订阅 · {xml_escape(PUBLIC_BASE)}</title></head>',
                 '<body>']
        for pid, title in entries:
            html_url = f"https://www.xiaoyuzhoufm.com/podcast/{pid}"
            xml_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
            lines.append(
                f'<outline type="rss" text={quoteattr(title)} title={quoteattr(title)} '
                f'xmlUrl={quoteattr(xml_url)} htmlUrl={quoteattr(html_url)}/>'
            )
        lines += ['</body>', '</opml>']
        payload = ("\n".join(lines) + "\n").encode("utf-8")
        self._send(200, payload, "text/x-opml; charset=utf-8",
                   filename="xiaoyuzhou.opml")
        self.log_message("OPML export: %d feeds", len(entries))

    def _redirect(self, dest: str, qs: dict[str, list[str]]) -> None:
        key_qs = self._key_qs(qs)
        if key_qs:
            dest += ("&" if "?" in dest else "?") + key_qs[1:]
        self.send_response(303)
        self.send_header("Location", dest)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _do_add(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        raw = (form.get("url") or form.get("link") or "").strip()
        match = re.search(r"([0-9a-fA-F]{24})", raw)
        if not match:
            return self._text(400, "链接或 ID 里找不到 24 位 pid")
        pid = match.group(1)
        try:
            podcast = client.podcast_detail(pid)
        except XyzError as exc:
            return self._text(400, f"添加失败：{exc}")
        title = str(podcast.get("title") or pid)
        author = str(podcast.get("author") or "")
        image_obj = podcast.get("image") or {}
        image = str(image_obj.get("picUrl") or "") if isinstance(image_obj, dict) else ""
        add_local_sub(pid, title, author, image)
        try:
            store.get(pid)
        except Exception as exc:  # noqa: BLE001 - subscription is already saved
            self.log_message("add %s: feed generation failed: %s", pid, exc)
        feed_url = f"{PUBLIC_BASE}/feed/{pid}.xml"
        key_qs = self._key_qs(qs)
        body = f"""
        <h1>已添加</h1>
        <p class="sub">{esc(title)}</p>
        <div class="card">
          <div class="muted">订阅地址</div>
          <div class="feed">
            <input type="text" readonly value="{esc(feed_url)}" onclick="this.select()">
            <button class="secondary" onclick="navigator.clipboard.writeText(this.previousElementSibling.value);this.textContent='已复制'">复制</button>
          </div>
          <p class="muted" style="margin-top:10px">
            <a href="{esc(feed_url)}">打开 RSS</a> ·
            <a href="/search{key_qs}">我的订阅</a> ·
            <a href="/{key_qs}">返回首页</a>
          </p>
        </div>"""
        self._send(200, page("已添加", body))

    def _do_subscribe(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        pid = (form.get("pid") or "").strip()
        if not PID_RE.match(pid):
            return self._text(400, "pid 不合法")
        add_local_sub(
            pid,
            (form.get("title") or pid).strip(),
            (form.get("author") or "").strip(),
            (form.get("image") or "").strip(),
        )
        q = (form.get("q") or "").strip()
        dest = form.get("next") or (f"/search?{urllib.parse.urlencode({'q': q})}" if q else "/manage")
        self._redirect(dest, qs)

    def _do_unsubscribe(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        pid = (form.get("pid") or "").strip()
        if not PID_RE.match(pid):
            return self._text(400, "pid 不合法")
        remove_local_sub(pid)
        q = (form.get("q") or "").strip()
        dest = form.get("next") or (f"/search?{urllib.parse.urlencode({'q': q})}" if q else "/manage")
        self._redirect(dest, qs)

    def _do_manage_refresh(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        pid = (form.get("pid") or "").strip()
        if not PID_RE.match(pid):
            return self._text(400, "pid 不合法")
        try:
            store.get(pid, force=True)
        except XyzError as exc:
            return self._text(502, f"刷新失败: {exc}")
        self.send_response(303)
        self.send_header("Location", "/manage" + self._key_qs(qs))
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _do_manage_delete(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        pid = (form.get("pid") or "").strip()
        if not PID_RE.match(pid):
            return self._text(400, "pid 不合法")
        store.delete(pid)
        self.send_response(303)
        self.send_header("Location", "/manage" + self._key_qs(qs))
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _combined_feed(self, qs: dict[str, list[str]]) -> None:
        raw = (qs.get("pids") or [""])[0].strip()
        pids: list[str] = []
        if raw:
            pids = [p for p in re.split(r"[,\s]+", raw) if PID_RE.match(p)]
            if not pids:
                return self._text(400, "pids 参数不合法")
        else:
            # Only real subscriptions: local list + 小宇宙 account. Cached feeds
            # that were merely opened are NOT part of the merged feed.
            pids = [str(s.get("pid") or "") for s in load_local_subs()]
            try:
                pids += [str(i.get("pid") or "") for i in get_subscriptions()]
            except XyzError:
                pass
            pids = [p for p in pids if PID_RE.match(p)]

        seen: set[str] = set()
        ordered: list[str] = []
        for pid in pids:
            if pid not in seen:
                seen.add(pid)
                ordered.append(pid)
        if not ordered:
            return self._text(
                404,
                "没有可合并的 feed：先在首页搜索并打开几个节目的 RSS，"
                "或用 ?pids=pid1,pid2 指定",
            )

        feeds: list[tuple[str, bytes]] = []
        for pid in ordered:
            try:
                xml, _ = store.get(pid)
                feeds.append((pid, xml))
            except Exception as exc:  # noqa: BLE001
                self.log_message("combined: skip %s: %s", pid, exc)
        if not feeds:
            return self._text(502, "合并订阅生成失败：所有节目都拉取失败")

        combined = build_combined(
            feeds, PUBLIC_BASE,
            per_show=COMBINED_PER_SHOW, max_items=COMBINED_MAX_ITEMS,
        )
        self._send(200, combined, "application/rss+xml; charset=utf-8",
                   cache="public, max-age=300")
        self.log_message("combined feed: %d podcasts, %d sources", len(feeds), len(ordered))

    def _feed(self, pid: str, qs: dict[str, list[str]]) -> None:
        force = (qs.get("refresh") or [""])[0] in ("1", "true", "yes")
        try:
            xml, meta = store.get(pid, force=force)
        except XyzError as exc:
            return self._text(502, f"生成失败: {exc}")
        except Exception as exc:  # noqa: BLE001
            traceback.print_exc()
            return self._text(500, f"生成失败: {exc}")
        self._send(200, xml, "application/rss+xml; charset=utf-8",
                   cache="public, max-age=300")

    # ---------- POST ----------

    def do_POST(self) -> None:  # noqa: N802
        self._set_key_cookie = False
        self._raw_body = None
        try:
            self._read_body()  # always drain, even if the route ignores the body
            parsed = self._url()
            qs = self._query()
            if GPODDER_PATH and (parsed.path == GPODDER_PATH or
                                 parsed.path.startswith(GPODDER_PATH + "/")):
                return self._gpodder("POST", parsed.path[len(GPODDER_PATH):] or "/", qs)
            if parsed.path == "/login":
                return self._do_login(qs)
            if parsed.path == "/manage/refresh":
                return self._do_manage_refresh(qs)
            if parsed.path == "/manage/delete":
                return self._do_manage_delete(qs)
            if parsed.path == "/subscribe":
                return self._do_subscribe(qs)
            if parsed.path == "/unsubscribe":
                return self._do_unsubscribe(qs)
            if parsed.path == "/add":
                return self._do_add(qs)
            if parsed.path == "/sendcode":
                return self._do_sendcode(qs)
            if parsed.path == "/logout":
                client.logout()
                return self._send(303, b"", "text/plain", "no-store")
            return self._text(404, "not found")
        except BrokenPipeError:
            pass
        except Exception:  # noqa: BLE001
            traceback.print_exc()
            try:
                self._text(500, "internal error")
            except Exception:  # noqa: BLE001
                pass

    def _form(self) -> dict[str, str]:
        raw = self._read_body()
        try:
            data = urllib.parse.parse_qs(raw.decode("utf-8"), keep_blank_values=True)
        except UnicodeDecodeError:
            data = {}
        return {k: (v[0] if v else "") for k, v in data.items()}

    def _do_login(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        if XYZ_MODE == "web":
            return self._text(400, "当前是免登录网页模式，不需要登录")
        form = self._form()
        phone = (form.get("phone") or "").strip()
        code = (form.get("code") or "").strip()
        area = (form.get("area") or "+86").strip() or "+86"
        key_qs = self._key_qs(qs)
        if not phone or not code:
            return self._text(400, "手机号和验证码不能为空")
        try:
            client.login(phone, code, area)
        except XyzError as exc:
            body = f"""
            <h1>登录失败</h1>
            <div class="card notice err">{esc(exc)}</div>
            <div class="card"><a href="/login{key_qs}">重试</a></div>"""
            return self._send(400, page("登录失败", body))
        self.send_response(303)
        self.send_header("Location", "/" + key_qs)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _do_sendcode(self, qs: dict[str, list[str]]) -> None:
        if not self._key_ok(qs):
            return self._text(401, "缺少或错误的 key")
        form = self._form()
        phone = (form.get("phone") or "").strip()
        area = (form.get("area") or "+86").strip() or "+86"
        if not phone:
            return self._text(400, "缺少手机号")
        try:
            client.send_code(phone, area)
        except XyzError as exc:
            return self._text(400, str(exc))
        self._text(200, "验证码已发送（如遇滑块验证，请在 App 内获取）")


def main() -> None:
    os.makedirs(DATA_DIR, exist_ok=True)
    server = ThreadingHTTPServer(("0.0.0.0", PORT), Handler)
    server.daemon_threads = True
    sys.stderr.write(
        f"xiaoyuzhou-rss listening on :{PORT}  mode={XYZ_MODE}  "
        f"xyz={XYZ_BASE if XYZ_MODE == 'proxy' else XYZ_UPSTREAM}  "
        f"public={PUBLIC_BASE}  ttl={FEED_TTL}s  ui_key={'on' if UI_KEY else 'off'}\n"
    )
    server.serve_forever()


if __name__ == "__main__":
    main()
