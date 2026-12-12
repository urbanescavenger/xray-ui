"""Build a standards-compliant podcast RSS feed from ultrazg/xyz data."""

from __future__ import annotations

import html
import json
import os
import re
import threading
import time
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from email.utils import format_datetime, parsedate_to_datetime
from xml.sax.saxutils import escape, quoteattr

from xyz import XyzClient, XyzError

ITUNES_NS = "http://www.itunes.com/dtds/podcast-1.0.dtd"
ATOM_NS = "http://www.w3.org/2005/Atom"
CONTENT_NS = "http://purl.org/rss/1.0/modules/content/"

ET.register_namespace("itunes", ITUNES_NS)
ET.register_namespace("atom", ATOM_NS)
ET.register_namespace("content", CONTENT_NS)

SHOW_URL = "https://www.xiaoyuzhoufm.com/podcast/{pid}"
EPISODE_URL = "https://www.xiaoyuzhoufm.com/episode/{eid}"


def _cdata(text: str) -> str:
    text = text or ""
    return "<![CDATA[" + text.replace("]]>", "]]]]><![CDATA[>") + "]]>"


def parse_datetime(value: str | None) -> datetime | None:
    if not value:
        return None
    try:
        dt = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        try:
            dt = parsedate_to_datetime(value)
        except (TypeError, ValueError):
            return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc)


def _plain(text: str, limit: int = 500) -> str:
    text = re.sub(r"<[^>]+>", " ", text or "")
    text = html.unescape(text)
    text = re.sub(r"\s+", " ", text).strip()
    return text[:limit]


def _first_podcaster_name(podcast: dict) -> str:
    people = podcast.get("podcasters") or []
    for person in people:
        if isinstance(person, dict) and person.get("nickname"):
            return str(person["nickname"])
    return ""


def _podcast_image(podcast: dict) -> str:
    image = podcast.get("image") or {}
    if isinstance(image, dict):
        return str(image.get("picUrl") or image.get("largePicUrl") or "")
    return ""


def _episode_audio(ep: dict, client: XyzClient | None) -> tuple[str, int, str] | None:
    """Return (url, length, mime) for an episode, or None if unavailable."""
    media = ep.get("media") or {}
    if not isinstance(media, dict):
        media = {}
    source = media.get("source") if isinstance(media, dict) else None
    url = ""
    if isinstance(source, dict):
        url = str(source.get("url") or "")
    if not url:
        enclosure = ep.get("enclosure") or {}
        if isinstance(enclosure, dict):
            url = str(enclosure.get("url") or "")
    if not url and ep.get("isPrivateMedia") and client is not None:
        # Only works when this account bought the episode in the 小宇宙 app.
        try:
            url = client.private_media(str(ep.get("eid") or "")) or ""
        except XyzError:
            url = ""
    if not url:
        return None
    try:
        length = int(media.get("size") or 0)
    except (TypeError, ValueError):
        length = 0
    mime = str(media.get("mimeType") or "audio/mp4")
    return url, length, mime


def build_rss(
    podcast: dict,
    episodes: list[dict],
    public_base: str,
    client: XyzClient | None = None,
) -> tuple[bytes, dict]:
    """Return (rss_xml_bytes, stats)."""
    public_base = public_base.rstrip("/")
    pid = str(podcast.get("pid") or "")
    title = str(podcast.get("title") or pid)
    author = str(podcast.get("author") or _first_podcaster_name(podcast))
    description = str(podcast.get("description") or podcast.get("brief") or "")
    image = _podcast_image(podcast)
    link = SHOW_URL.format(pid=pid)
    self_url = f"{public_base}/feed/{pid}.xml"

    items: list[tuple[datetime | None, dict, str, int, str]] = []
    skipped_paid = 0
    for ep in episodes:
        if not isinstance(ep, dict):
            continue
        eid = str(ep.get("eid") or "")
        if not eid:
            continue
        audio = _episode_audio(ep, client)
        if audio is None:
            skipped_paid += 1
            continue
        url, length, mime = audio
        items.append((parse_datetime(ep.get("pubDate")), ep, url, length, mime))

    # Newest first; entries without a parsable date go last.
    items.sort(key=lambda row: (row[0] is None, -(row[0].timestamp()) if row[0] else 0))

    now = datetime.now(timezone.utc)
    parts: list[str] = []
    add = parts.append
    add('<?xml version="1.0" encoding="UTF-8"?>')
    add(
        '<rss version="2.0" '
        'xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" '
        'xmlns:atom="http://www.w3.org/2005/Atom" '
        'xmlns:content="http://purl.org/rss/1.0/modules/content/">'
    )
    add("<channel>")
    add(f"<title>{escape(title)}</title>")
    add(f"<link>{escape(link)}</link>")
    add(f"<description>{_cdata(description)}</description>")
    add("<language>zh-cn</language>")
    add(f"<lastBuildDate>{format_datetime(now)}</lastBuildDate>")
    add(f"<generator>xiaoyuzhou-rss</generator>")
    add(f"<atom:link href={quoteattr(self_url)} rel=\"self\" type=\"application/rss+xml\"/>")
    if author:
        add(f"<itunes:author>{escape(author)}</itunes:author>")
        add(f"<managingEditor>{escape(author)}</managingEditor>")
    add(f"<itunes:summary>{_cdata(description)}</itunes:summary>")
    add("<itunes:explicit>false</itunes:explicit>")
    if image:
        add(f"<itunes:image href={quoteattr(image)}/>")
        add("<image>")
        add(f"<url>{escape(image)}</url>")
        add(f"<title>{escape(title)}</title>")
        add(f"<link>{escape(link)}</link>")
        add("</image>")

    for pub_dt, ep, url, length, mime in items:
        eid = str(ep.get("eid") or "")
        ep_title = str(ep.get("title") or eid)
        shownotes = str(ep.get("shownotes") or ep.get("description") or "")
        ep_link = EPISODE_URL.format(eid=eid)
        add("<item>")
        add(f"<title>{escape(ep_title)}</title>")
        add(f"<link>{escape(ep_link)}</link>")
        add(f"<guid isPermaLink=\"false\">{escape(eid)}</guid>")
        if pub_dt:
            add(f"<pubDate>{format_datetime(pub_dt)}</pubDate>")
        add(f"<description>{_cdata(shownotes)}</description>")
        add(f"<content:encoded>{_cdata(shownotes)}</content:encoded>")
        add(f"<itunes:summary>{_cdata(_plain(shownotes))}</itunes:summary>")
        add(f"<enclosure url={quoteattr(url)} length=\"{length}\" type={quoteattr(mime)}/>")
        duration = 0
        try:
            duration = int(ep.get("duration") or 0)
        except (TypeError, ValueError):
            duration = 0
        add(f"<itunes:duration>{duration}</itunes:duration>")
        add("<itunes:explicit>false</itunes:explicit>")
        add("</item>")

    add("</channel>")
    add("</rss>")
    xml = "\n".join(parts).encode("utf-8")
    stats = {
        "pid": pid,
        "title": title,
        "items": len(items),
        "skipped": skipped_paid,
        "generated_at": int(now.timestamp()),
    }
    return xml, stats


def build_combined(feeds: list[tuple[str, bytes]], public_base: str,
                   title: str = "小宇宙合并订阅", per_show: int = 10,
                   max_items: int = 500) -> bytes:
    """Merge already-generated per-podcast RSS feeds into one feed.

    Each item title is prefixed with its podcast name so episodes remain
    distinguishable inside a single AntennaPod subscription. Only the newest
    `per_show` episodes of each show are kept (and at most `max_items` total),
    otherwise the merged feed becomes tens of MB and clients choke on it.
    """
    public_base = public_base.rstrip("/")
    rss = ET.Element("rss", {"version": "2.0"})
    channel = ET.SubElement(rss, "channel")
    sources: list[str] = []
    image = ""
    entries: list[tuple[datetime | None, ET.Element]] = []
    seen_guids: set[str] = set()

    for pid, xml_bytes in feeds:
        try:
            root = ET.fromstring(xml_bytes)
        except ET.ParseError:
            continue
        src = root.find("channel")
        if src is None:
            continue
        podcast_title = src.findtext("title") or pid
        sources.append(podcast_title)
        if not image:
            itunes_image = src.find(f"{{{ITUNES_NS}}}image")
            if itunes_image is not None:
                image = itunes_image.get("href") or ""
            if not image:
                image_el = src.find("image/url")
                if image_el is not None and image_el.text:
                    image = image_el.text
        taken = 0
        for item in src.findall("item"):
            if per_show and taken >= per_show:
                break
            guid = item.findtext("guid") or ""
            if guid and guid in seen_guids:
                continue
            if guid:
                seen_guids.add(guid)
            title_el = item.find("title")
            if title_el is not None and title_el.text:
                title_el.text = f"【{podcast_title}】 {title_el.text}"
            if item.find(f"{{{ITUNES_NS}}}author") is None:
                author_el = ET.SubElement(item, f"{{{ITUNES_NS}}}author")
                author_el.text = podcast_title
            entries.append((parse_datetime(item.findtext("pubDate")), item))
            taken += 1

    entries.sort(key=lambda row: (row[0] is None,
                                  -(row[0].timestamp()) if row[0] else 0))
    if max_items and len(entries) > max_items:
        entries = entries[:max_items]

    now = datetime.now(timezone.utc)
    ET.SubElement(channel, "title").text = title
    ET.SubElement(channel, "link").text = public_base + "/"
    desc = (f"合并 {len(sources)} 个小宇宙节目，每节目最多 {per_show} 集"
            if sources else title)
    ET.SubElement(channel, "description").text = desc
    ET.SubElement(channel, "language").text = "zh-cn"
    ET.SubElement(channel, "lastBuildDate").text = format_datetime(now)
    ET.SubElement(channel, "generator").text = "xiaoyuzhou-rss"
    ET.SubElement(channel, f"{{{ATOM_NS}}}link", {
        "href": f"{public_base}/feed/all.xml",
        "rel": "self",
        "type": "application/rss+xml",
    })
    ET.SubElement(channel, f"{{{ITUNES_NS}}}author").text = "小宇宙合并订阅"
    ET.SubElement(channel, f"{{{ITUNES_NS}}}summary").text = desc
    ET.SubElement(channel, f"{{{ITUNES_NS}}}explicit").text = "false"
    if image:
        ET.SubElement(channel, f"{{{ITUNES_NS}}}image", {"href": image})
        image_el = ET.SubElement(channel, "image")
        ET.SubElement(image_el, "url").text = image
        ET.SubElement(image_el, "title").text = title
        ET.SubElement(image_el, "link").text = public_base + "/"

    for _, item in entries:
        channel.append(item)

    return ET.tostring(rss, encoding="utf-8", xml_declaration=True) + b"\n"


def build_rss_merged(podcast: dict, episodes: list[dict], existing_xmls: list[bytes],
                     public_base: str, client: XyzClient | None = None
                     ) -> tuple[bytes, dict]:
    """Build a fresh feed and merge in items from cached/history feeds.

    Used by the no-account web mode: the public page only exposes the latest
    ~15 episodes, so older items are carried over (deduped by GUID).
    """
    fresh, stats = build_rss(podcast, episodes, public_base, client)
    sources = [x for x in existing_xmls if x]
    if not sources:
        return fresh, stats
    try:
        new_root = ET.fromstring(fresh)
    except ET.ParseError:
        return fresh, stats
    new_channel = new_root.find("channel")
    if new_channel is None:
        return fresh, stats

    trees = [new_root]
    for xml in sources:
        try:
            trees.append(ET.fromstring(xml))
        except ET.ParseError:
            continue

    merged: list[tuple[datetime | None, ET.Element]] = []
    seen: set[str] = set()
    for tree in trees:
        channel = tree.find("channel")
        if channel is None:
            continue
        for item in channel.findall("item"):
            guid = item.findtext("guid") or ""
            if guid:
                if guid in seen:
                    continue
                seen.add(guid)
            merged.append((parse_datetime(item.findtext("pubDate")), item))
    merged.sort(key=lambda row: (row[0] is None,
                                 -(row[0].timestamp()) if row[0] else 0))

    for item in list(new_channel.findall("item")):
        new_channel.remove(item)
    for _, item in merged:
        new_channel.append(item)

    stats = dict(stats)
    stats["items"] = len(merged)
    stats["merged_from_cache"] = max(0, len(merged) - len(episodes))
    return ET.tostring(new_root, encoding="utf-8", xml_declaration=True) + b"\n", stats


class FeedStore:
    """Disk-cached feed builder. Serves stale content if the upstream fails."""

    def __init__(self, client: XyzClient, data_dir: str, public_base: str, ttl: int,
                 merge_history: bool = False):
        self.client = client
        self.data_dir = data_dir
        self.public_base = public_base
        self.ttl = max(60, int(ttl))
        self.merge_history = merge_history
        self.cache_dir = os.path.join(data_dir, "cache")
        self.history_dir = os.path.join(data_dir, "history")
        os.makedirs(self.cache_dir, exist_ok=True)
        os.makedirs(self.history_dir, exist_ok=True)
        self._locks: dict[str, threading.Lock] = {}
        self._locks_guard = threading.Lock()

    def _lock(self, pid: str) -> threading.Lock:
        with self._locks_guard:
            lock = self._locks.get(pid)
            if lock is None:
                lock = threading.Lock()
                self._locks[pid] = lock
            return lock

    def _paths(self, pid: str) -> tuple[str, str]:
        return (
            os.path.join(self.cache_dir, f"{pid}.xml"),
            os.path.join(self.cache_dir, f"{pid}.json"),
        )

    def _history_path(self, pid: str) -> str:
        return os.path.join(self.history_dir, f"{pid}.xml")

    def list_cached(self) -> list[dict]:
        out: list[dict] = []
        try:
            names = os.listdir(self.cache_dir)
        except OSError:
            return out
        for name in names:
            if not name.endswith(".json") or name.endswith(".json.tmp"):
                continue
            pid = name[:-5]
            try:
                with open(os.path.join(self.cache_dir, name), "r", encoding="utf-8") as f:
                    meta = json.load(f)
            except (OSError, ValueError):
                continue
            if not isinstance(meta, dict):
                continue
            meta = dict(meta)
            meta["pid"] = pid
            out.append(meta)
        out.sort(key=lambda m: int(m.get("generated_at") or 0), reverse=True)
        return out

    def delete(self, pid: str) -> None:
        xml_path, meta_path = self._paths(pid)
        for path in (xml_path, meta_path, xml_path + ".tmp", meta_path + ".tmp"):
            try:
                os.remove(path)
            except FileNotFoundError:
                pass

    def _fresh(self, meta_path: str) -> bool:
        try:
            with open(meta_path, "r", encoding="utf-8") as f:
                meta = json.load(f)
            return int(time.time()) - int(meta.get("generated_at", 0)) < self.ttl
        except (FileNotFoundError, ValueError, OSError):
            return False

    def get(self, pid: str, force: bool = False) -> tuple[bytes, dict]:
        xml_path, meta_path = self._paths(pid)
        with self._lock(pid):
            if not force and self._fresh(meta_path):
                try:
                    with open(xml_path, "rb") as f:
                        with open(meta_path, "r", encoding="utf-8") as m:
                            meta = json.load(m)
                        return f.read(), meta
                except OSError:
                    pass

            try:
                existing_items: list[bytes] = []
                try:
                    with open(xml_path, "rb") as f:
                        existing_items.append(f.read())
                except OSError:
                    pass
                history_path = self._history_path(pid)
                if self.merge_history:
                    try:
                        with open(history_path, "rb") as f:
                            existing_items.append(f.read())
                    except OSError:
                        pass

                podcast = self.client.podcast_detail(pid)
                if not podcast:
                    raise XyzError(f"节目 {pid} 不存在或无权访问")
                episodes = self.client.episodes(pid)
                if self.merge_history and existing_items:
                    xml, stats = build_rss_merged(
                        podcast, episodes, existing_items, self.public_base, self.client)
                else:
                    xml, stats = build_rss(
                        podcast, episodes, self.public_base, self.client)
                with open(xml_path + ".tmp", "wb") as f:
                    f.write(xml)
                with open(meta_path + ".tmp", "w", encoding="utf-8") as f:
                    json.dump(stats, f, ensure_ascii=False)
                os.replace(xml_path + ".tmp", xml_path)
                os.replace(meta_path + ".tmp", meta_path)
                if self.merge_history:
                    # Permanent archive: survives cache deletion and web's 15-item limit.
                    with open(history_path + ".tmp", "wb") as f:
                        f.write(xml)
                    os.replace(history_path + ".tmp", history_path)
                return xml, stats
            except Exception as exc:  # noqa: BLE001 - serve stale on any upstream failure
                for stale_path in (xml_path, self._history_path(pid)):
                    try:
                        with open(stale_path, "rb") as f:
                            stale = f.read()
                        meta = {"stale": True, "error": str(exc)}
                        try:
                            with open(meta_path, "r", encoding="utf-8") as m:
                                meta.update(json.load(m))
                            meta["stale"] = True
                            meta["error"] = str(exc)
                        except (OSError, ValueError):
                            pass
                        return stale, meta
                    except OSError:
                        continue
                raise
