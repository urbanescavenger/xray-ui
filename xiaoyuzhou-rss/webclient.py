"""No-account client: parse the public 小宇宙 podcast page (__NEXT_DATA__).

The public page exposes the podcast metadata and its latest ~15 episodes,
including media.xyzcdn.net audio URLs. Older episodes are not available
without an account, so the feed builder merges them with the local cache.
"""

from __future__ import annotations

import json
import re
import threading
import time
import urllib.error
import urllib.request

from xyz import XyzError

MOBILE_UA = (
    "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4_1 like Mac OS X) "
    "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 "
    "Mobile/15E148 Safari/604.1"
)
NEXT_DATA_RE = re.compile(
    r'<script id="__NEXT_DATA__" type="application/json">(.*?)</script>',
    re.S,
)


class WebClient:
    def __init__(self, base: str = "https://www.xiaoyuzhoufm.com",
                 timeout: int = 25, page_ttl: int = 120):
        self.base = base.rstrip("/")
        self.timeout = timeout
        self.page_ttl = page_ttl
        self._lock = threading.Lock()
        self._cache: dict[str, tuple[float, dict]] = {}

    def _podcast(self, pid: str) -> dict:
        now = time.time()
        with self._lock:
            hit = self._cache.get(pid)
            if hit and now - hit[0] < self.page_ttl:
                return hit[1]

        url = f"{self.base}/podcast/{pid}"
        req = urllib.request.Request(url, headers={
            "User-Agent": MOBILE_UA,
            "Accept": "text/html,application/xhtml+xml",
            "Accept-Language": "zh-CN,zh;q=0.9",
        })
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                html = resp.read().decode("utf-8", errors="replace")
        except urllib.error.HTTPError as exc:
            raise XyzError(f"网页抓取失败 HTTP {exc.code}（pid={pid}）") from exc
        except OSError as exc:
            raise XyzError(f"网页抓取失败: {exc}") from exc

        match = NEXT_DATA_RE.search(html)
        if not match:
            raise XyzError("页面结构变化：找不到 __NEXT_DATA__")
        try:
            data = json.loads(match.group(1))
        except ValueError as exc:
            raise XyzError(f"页面 JSON 解析失败: {exc}") from exc
        podcast = ((data.get("props") or {}).get("pageProps") or {}).get("podcast")
        if not isinstance(podcast, dict):
            raise XyzError("页面里没有 podcast 数据（可能被 WAF 拦了）")

        with self._lock:
            self._cache[pid] = (now, podcast)
        return podcast

    # Interface compatible with XyzClient, so FeedStore need not care.

    def podcast_detail(self, pid: str) -> dict:
        podcast = self._podcast(pid)
        return {k: v for k, v in podcast.items() if k != "episodes"}

    def episodes(self, pid: str) -> list[dict]:
        episodes = self._podcast(pid).get("episodes") or []
        return [ep for ep in episodes if isinstance(ep, dict)]

    def logged_in(self) -> bool:
        return False

    def logout(self) -> None:
        return None

    def subscriptions(self) -> list[dict]:
        return []

    def search_podcasts(self, keyword: str) -> list[dict]:
        return []

    def private_media(self, eid: str) -> str | None:
        return None
