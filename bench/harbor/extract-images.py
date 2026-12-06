#!/usr/bin/env python3
"""从华为 OBS 上的 Terminal-Bench OCI 归档里按需抽取指定镜像。

源包是 49.7 GiB 的 OCI layout tar（成员为 ``blobs/sha256/<digest>``，尾部是
``index.json`` / ``manifest.json`` / ``oci-layout`` / ``repositories``）。整包导入要
100GB 以上，本机放不下，所以这里只做三件事：

1. HTTP Range 读包尾的元数据，再沿 tar 成员头做一次「只读 512 字节头、跳过数据」
   的游走，得到「digest → 偏移 + 长度」索引。全程不下载整包。
2. 按镜像名挑出 manifest 里列出的 config 与 layer blob，输出 ``docker load`` 能直接
   吃的 docker-archive tar（每个镜像一个 tar）。
3. 共享层只下一次（spool 按 digest 缓存），Range 分块失败重试，所有 blob 校验
   sha256，失败时明确报错而不是产出坏包。

用法：

    # 只看索引和预计大小，不下载任何 blob
    python3 bench/harbor/extract-images.py --dry-run \
        --only alexgshaw/compile-compcert:20251031,alexgshaw/hf-model-inference:20251031

    # 真正抽取（产物放到 bench/images/）
    python3 bench/harbor/extract-images.py --only alexgshaw/compile-compcert:20251031
    docker load -i bench/images/compile-compcert-20251031.tar

只读 OBS，不写入任何远端对象。
"""

from __future__ import annotations

import argparse
import hashlib
import http.client
import io
import json
import os
import re
import shutil
import sys
import tarfile
import time
import urllib.error
import urllib.parse

DEFAULT_URL = (
    "https://aisbench.obs.cn-north-4.myhuaweicloud.com/terminal-bench-2-images/"
    "terminal-bench-2-prepared-images_aarch64.tar"
)
BLOCK = 512
DEFAULT_TAG = "20251031"
CHUNK = 4 * 1024 * 1024
TAIL_WINDOW = 1 * 1024 * 1024
WALK_BUFFER = 64 * 1024
INDEX_CACHE_VERSION = 3
ASSUMED_MBPS = 6.0

try:  # requests 是可选的，只用来复用连接（几百次 Range 请求时握手开销明显）
    import requests  # type: ignore
except ImportError:  # pragma: no cover - 标准库兜底
    requests = None


class ExtractError(RuntimeError):
    """脚本里所有可预期的失败都收敛到这里，让命令行给出单行明确原因。"""


def log(msg: str) -> None:
    print(msg, file=sys.stderr, flush=True)


def human(n: float) -> str:
    for unit, scale in (("GiB", 1 << 30), ("MiB", 1 << 20), ("KiB", 1 << 10)):
        if n >= scale:
            return f"{n / scale:.2f} {unit}"
    return f"{int(n)} B"


# ---------------------------------------------------------------- HTTP Range

RETRYABLE = (
    urllib.error.HTTPError,
    urllib.error.URLError,
    OSError,
    http.client.HTTPException,
    ExtractError,
)


class Remote:
    """只读 Range 读取器：连接复用、分块重试、断点续传、校验 Content-Range。"""

    def __init__(self, url: str, retries: int = 3, timeout: float = 60.0) -> None:
        self.url = url
        self.retries = retries
        self.timeout = timeout
        self.total = 0
        self.downloaded = 0
        self.requests = 0
        self._session = requests.Session() if requests is not None else None
        parts = urllib.parse.urlsplit(url)
        self._https = parts.scheme == "https"
        self._host = parts.hostname or ""
        self._port = parts.port or (443 if self._https else 80)
        self._path = parts.path + (f"?{parts.query}" if parts.query else "")
        self._conn = None

    # -- 连接管理

    def _connect(self):
        if self._conn is None:
            cls = (
                http.client.HTTPSConnection if self._https else http.client.HTTPConnection
            )
            self._conn = cls(self._host, self._port, timeout=self.timeout)
        return self._conn

    def _drop(self) -> None:
        if self._conn is not None:
            try:
                self._conn.close()
            except OSError:
                pass
            self._conn = None

    # -- 底层请求

    def _iter(self, start: int, end: int, chunk: int = CHUNK):
        headers = {"Range": f"bytes={start}-{end}", "Accept-Encoding": "identity"}
        if self._session is not None:
            resp = self._session.get(
                self.url, headers=headers, timeout=self.timeout, stream=True
            )
            try:
                if resp.status_code not in (206, 200):
                    raise ExtractError(
                        f"Range 请求失败：HTTP {resp.status_code} (bytes={start}-{end})"
                    )
                if resp.status_code == 206:
                    self._check_content_range(resp.headers.get("Content-Range"), start)
                elif start:
                    raise ExtractError("服务器忽略了 Range 请求（返回 200 全量）")
                for data in resp.iter_content(chunk_size=chunk):
                    if data:
                        yield data
            finally:
                self._session and resp.close()
            return

        self.requests += 1
        conn = self._connect()
        conn.request("GET", self._path, headers=headers)
        resp = conn.getresponse()
        if resp.status not in (206, 200):
            detail = resp.read(200).decode("utf-8", "replace").strip()
            self._drop()
            raise ExtractError(
                f"Range 请求失败：HTTP {resp.status} (bytes={start}-{end}) {detail}"
            )
        if resp.status == 206:
            self._check_content_range(resp.headers.get("Content-Range"), start)
        elif start:
            self._drop()
            raise ExtractError("服务器忽略了 Range 请求（返回 200 全量），拒绝使用")
        try:
            while True:
                data = resp.read(chunk)
                if not data:
                    break
                yield data
        except BaseException:
            self._drop()
            raise

    def _check_content_range(self, header: str | None, start: int) -> None:
        if not header:
            return
        try:
            _, spec = header.split(" ", 1)
            span, total = spec.split("/", 1)
            lo = int(span.split("-", 1)[0])
            self.total = int(total)
        except ValueError:
            return
        if lo != start:
            raise ExtractError(
                f"服务器返回的 Content-Range 起点不一致：期望 {start}，得到 {lo}"
            )

    def _with_retry(self, what: str, fn):
        last = None
        for attempt in range(self.retries + 1):
            try:
                return fn()
            except RETRYABLE as exc:
                last = exc
                self._drop()
                if attempt >= self.retries:
                    break
                wait = 2 * (attempt + 1)
                log(f"  ! {what} 失败（{exc}），{wait}s 后第 {attempt + 1} 次重试")
                time.sleep(wait)
        raise ExtractError(f"{what} 连续 {self.retries + 1} 次失败：{last}")

    # -- 对外接口

    def size(self) -> int:
        if self.total:
            return self.total
        if self._session is not None:
            try:
                resp = self._session.head(self.url, timeout=self.timeout, allow_redirects=True)
                if resp.status_code == 200 and resp.headers.get("Content-Length"):
                    self.total = int(resp.headers["Content-Length"])
                    return self.total
            except (OSError, ExtractError):
                pass
        self.read(0, 1)
        if not self.total:
            raise ExtractError("拿不到对象总长度（HEAD 与 Range 都没给出 Content-Range）")
        return self.total

    def read(self, start: int, length: int) -> bytes:
        if length <= 0:
            return b""

        def go() -> bytes:
            buf = io.BytesIO()
            for data in self._iter(start, start + length - 1):
                buf.write(data)
            return buf.getvalue()

        out = self._with_retry(f"读取 {length} B @ {start}", go)
        if len(out) < length:
            raise ExtractError(
                f"读取 {length} B @ {start} 只拿到 {len(out)} B，包可能被截断"
            )
        self.downloaded += length
        return out[:length]

    def save(self, start: int, length: int, path: str) -> tuple[str, int]:
        """把 [start, start+length) 流式落盘并返回 (sha256, 字节数)，断点续传。"""
        hasher = hashlib.sha256()
        written = 0
        attempts = 0
        with open(path, "wb") as fh:
            while written < length:
                chunk_len = min(CHUNK, length - written)
                begin = start + written
                endp = begin + chunk_len - 1

                def go() -> int:
                    moved = 0
                    for data in self._iter(begin, endp):
                        fh.write(data)
                        hasher.update(data)
                        moved += len(data)
                        if moved >= chunk_len:
                            break
                    return moved

                try:
                    moved = go()
                except RETRYABLE as exc:
                    attempts += 1
                    self._drop()
                    if attempts > self.retries:
                        raise ExtractError(
                            f"下载 {path} 已写入 {written}/{length} B 后连续失败：{exc}"
                        )
                    wait = 2 * attempts
                    log(
                        f"  ! 下载中断（{exc}），{wait}s 后从 {written} B 处续传"
                        f"（第 {attempts} 次重试）"
                    )
                    time.sleep(wait)
                    continue
                if moved == 0:
                    raise ExtractError(f"下载 {path} 在 {written}/{length} B 处空响应")
                if moved > chunk_len:
                    self._drop()
                attempts = 0
                written += moved
                self.downloaded += moved
            fh.flush()
            os.fsync(fh.fileno())
        return hasher.hexdigest(), written


# ---------------------------------------------------------------- tar 结构


def parse_header(buf: bytes) -> dict | None:
    """解析一个 512 B tar 成员头；非法返回 None。"""
    if len(buf) < BLOCK or not buf.strip(b"\0"):
        return None
    try:
        want = int(buf[148:156].split(b"\0", 1)[0].strip() or b"0", 8)
    except ValueError:
        return None
    unsigned = sum(buf[0:148]) + 32 * 8 + sum(buf[156:BLOCK])
    if unsigned != want:
        signed = sum(b - 256 if b > 127 else b for b in buf[0:148]) + 32 * 8 + sum(
            b - 256 if b > 127 else b for b in buf[156:BLOCK]
        )
        if signed != want:
            return None
    raw_name = buf[0:100].split(b"\0", 1)[0]
    prefix = buf[345:500].split(b"\0", 1)[0] if buf[257:262] == b"ustar" else b""
    name = (prefix + b"/" + raw_name if prefix else raw_name).decode("utf-8", "replace")
    try:
        size = int(buf[124:136].split(b"\0", 1)[0].strip() or b"0", 8)
    except ValueError:
        return None
    return {
        "name": name,
        "size": size,
        "type": buf[156:157].decode("latin-1"),
    }


def parse_pax(raw: bytes) -> dict:
    """解析 PAX 扩展头记录（``len key=value\\n``）；超出 ustar 八进制上限的大
    blob 会用 PAX 记录真实 ``size``，紧跟的 ustar 头里 size 字段是 0。"""
    out: dict[str, str] = {}
    pos = 0
    while pos < len(raw):
        space = raw.find(b" ", pos)
        if space < 0:
            break
        try:
            length = int(raw[pos:space])
        except ValueError:
            break
        if length <= 0 or pos + length > len(raw):
            break
        record = raw[space + 1 : pos + length]
        if record.endswith(b"\n"):
            record = record[:-1]
        key, _, value = record.partition(b"=")
        out[key.decode("utf-8", "replace")] = value.decode("utf-8", "replace")
        pos += length
    return out


def member_end(offset: int, size: int) -> int:
    return offset + BLOCK + (size + BLOCK - 1) // BLOCK * BLOCK


BLOB_RE = re.compile(r"^blobs/sha256/([0-9a-f]{64})$")
FINAL_NAMES = ("index.json", "manifest.json", "oci-layout", "repositories")


class TarWalker:
    """沿成员头游走：只读头、按 size 跳过数据，绝不假装内层文件就是外层成员。

    归档里存在外层 blob 头 ``size`` 写成 0 的情况（本包里是一个 8.1 GiB 的
    layer，超过某种长度上限后被写成 0）。所以尺寸优先用 metadata 里的真实值
    （``manifest.json`` 的 ``LayerSources`` 与 ``index.json`` 的 manifest 尺寸），
    头里的值只作对照；遇到零块或非法头则向后重同步，而不是「落进 layer 内部把
    rootfs 文件名当成员」。
    """

    def __init__(self, remote: Remote, expected: dict | None = None) -> None:
        self.remote = remote
        self.total = 0
        self.expected = dict(expected or {})
        self.members: dict[str, tuple[int, int]] = {}
        self.blobs: dict[str, tuple[int, int]] = {}
        self.inner_members = 0
        self.pax_headers: list[dict] = []
        self.pax_count = 0
        self.size_overrides: list[tuple[str, int, int]] = []
        self.resyncs: list[tuple[int, int]] = []
        self._buf_start = -1
        self._buf = b""

    def header(self, pos: int) -> bytes:
        if not (self._buf_start <= pos and pos + BLOCK <= self._buf_start + len(self._buf)):
            want = min(WALK_BUFFER, self.remote.size() - pos)
            self._buf = self.remote.read(pos, want)
            self._buf_start = pos
        rel = pos - self._buf_start
        return self._buf[rel : rel + BLOCK]

    def resync(self, pos: int, span: int = 64 * 1024 * 1024, chunk: int = 1024 * 1024):
        """从 pos 向后找下一个合法外层成员头；找不到返回 None。"""
        total = self.remote.size()
        start = pos + (-pos) % BLOCK
        limit = min(total, pos + span)
        while start + BLOCK <= limit:
            data = self.remote.read(start, min(chunk, limit - start))
            for off in range(0, len(data) - BLOCK + 1, BLOCK):
                info = parse_header(data[off : off + BLOCK])
                if not info:
                    continue
                if BLOB_RE.match(info["name"]) or info["name"] in FINAL_NAMES:
                    return start + off
            start += len(data) - len(data) % BLOCK
        return None

    def walk(self) -> None:
        total = self.remote.size()
        pos = 0
        n = 0
        started = time.time()
        while pos + BLOCK <= total:
            head = self.header(pos)
            info = parse_header(head)
            if info is None:
                if not head.strip(b"\0"):
                    nxt = self.resync(pos)
                    if nxt is None:
                        log(f"  归档末尾：{pos} B 之后 64 MiB 内没有更多成员（总长 {total} B）")
                        break
                    self.resyncs.append((pos, nxt))
                    log(f"  ! {pos} B 处遇到零块，向后重同步到 {nxt} B")
                    pos = nxt
                    continue
                raise ExtractError(
                    f"tar 成员头解析失败：偏移 {pos} 不是合法头。"
                    "包布局与预期不符，拒绝继续（不产出坏包）。"
                )
            if info["type"] == "x":  # PAX 扩展头：作用于紧随其后的成员
                pax = parse_pax(self.remote.read(pos + BLOCK, info["size"]))
                self.pax_headers.append(pax)
                self.pax_count += 1
                pos = member_end(pos, info["size"])
                continue
            if info["type"] == "g":  # 全局 PAX 头，跳过
                pos = member_end(pos, info["size"])
                continue
            pax = self.pax_headers.pop(0) if self.pax_headers else {}
            name = pax.get("path") or info["name"]
            header_size = info["size"]
            if "size" in pax:
                try:
                    header_size = int(pax["size"])
                except ValueError:
                    raise ExtractError(f"PAX 头里的 size 不是整数：{pax['size']!r}")
            match = BLOB_RE.match(name)
            if match:
                digest = match.group(1)
                size = header_size
                expect = self.expected.get(digest)
                if expect is not None and expect != size:
                    self.size_overrides.append((digest, size, expect))
                    if len(self.size_overrides) == 1:
                        log(
                            f"  ! {digest[:16]}… 外层头 size={size}，metadata 说 {expect}；"
                            "按 metadata 跳过（该现象会让朴素 walker 落进 layer 内部）"
                        )
                    size = expect
                elif size == 0:
                    raise ExtractError(
                        f"{digest[:16]}… 的外层头 size=0、PAX 里也没有 size、"
                        "metadata 里也查不到，无法安全跳过；拒绝继续"
                    )
                self.blobs[digest] = (pos, size)
                self.members[name] = (pos, size)
                pos = member_end(pos, size)
            elif name in FINAL_NAMES:
                self.members[name] = (pos, info["size"])
                pos = member_end(pos, info["size"])
            elif info["type"] == "5" or name in ("blobs", "blobs/"):
                pos = member_end(pos, info["size"])
            else:
                self.inner_members += 1
                pos = member_end(pos, info["size"])
            n += 1
            if n % 5000 == 0:
                log(
                    f"  … 已游走 {n} 个成员，{pos} B / {human(total)}"
                    f"（{time.time() - started:.0f}s）"
                )
        else:
            raise ExtractError(f"游走到 {pos} B 仍未见到归档结尾（总长 {total} B）")

        missing = [name for name in FINAL_NAMES if name not in self.members]
        if missing:
            raise ExtractError(
                f"游走没有覆盖到归档元数据 {missing}（停在 {pos} B，总长 {total} B）："
                "成员索引不可信，拒绝继续"
            )
        log(
            f"  游走完成：{len(self.blobs)} 个 blob，停在 {pos} B / {total} B，"
            f"用时 {time.time() - started:.0f}s，{self.remote.requests} 个 Range 请求"
        )
        if self.pax_count:
            log(
                f"  处理了 {self.pax_count} 个 PAX 扩展头"
                "（ustar 的八进制 size 上限 8 GiB，超限的 blob 真实长度只在这里）"
            )
        if self.size_overrides:
            log(f"  用 metadata 尺寸纠正了 {len(self.size_overrides)} 个外层头")
        if self.resyncs:
            log(f"  重同步 {len(self.resyncs)} 次")
        if self.inner_members:
            log(
                f"  ! 把 {self.inner_members} 个内层文件误当作外层成员走过（不计入索引），"
                "说明仍有多处头尺寸不可信"
            )


def scan_tail(remote: Remote, wanted: tuple[str, ...]) -> dict[str, tuple[int, int]]:
    """从包尾向后扫 512 对齐的成员头，找出元数据文件的位置。"""
    total = remote.size()
    window = min(TAIL_WINDOW, total)
    while True:
        start = max(0, total - window)
        start -= start % BLOCK
        data = remote.read(start, total - start)
        found: dict[str, tuple[int, int]] = {}
        first = (-start) % BLOCK
        for off in range(first, len(data) - BLOCK + 1, BLOCK):
            info = parse_header(data[off : off + BLOCK])
            if info and info["name"] in wanted:
                abs_off = start + off
                if abs_off + BLOCK + info["size"] <= total:
                    found[info["name"]] = (abs_off, info["size"])
        missing = [n for n in wanted if n not in found]
        if not missing:
            return found
        if start == 0:
            raise ExtractError(f"包内找不到这些元数据成员：{missing}")
        window *= 4
        log(f"  尾部 {human(window)} 内缺 {missing}，扩大扫描窗口")


def read_member(remote: Remote, loc: tuple[int, int]) -> bytes:
    offset, size = loc
    return remote.read(offset + BLOCK, size)


# ---------------------------------------------------------------- 镜像索引


def normalize_name(name: str) -> str:
    name = name.strip()
    if name.startswith("docker.io/"):
        name = name[len("docker.io/") :]
    if name.startswith("index.docker.io/"):
        name = name[len("index.docker.io/") :]
    if ":" not in name.rsplit("/", 1)[-1]:
        name = f"{name}:{DEFAULT_TAG}"
    return name


class ImageIndex:
    def __init__(self, oci: dict, docker: list, walker: TarWalker) -> None:
        self.walker = walker
        self.entries: dict[str, dict] = {}
        for item in docker:
            tags = item.get("RepoTags") or []
            if not tags:
                continue
            sizes = {
                digest: src.get("size", 0)
                for digest, src in (item.get("LayerSources") or {}).items()
            }
            layers = []
            for path in item.get("Layers") or []:
                digest = path.rsplit("/", 1)[-1]
                layers.append({"digest": digest, "size": sizes.get("sha256:" + digest, 0)})
            config = (item.get("Config") or "").rsplit("/", 1)[-1]
            for tag in tags:
                self.entries[normalize_name(tag)] = {
                    "name": tag,
                    "config": config,
                    "layers": layers,
                }
        # OCI index 只用来核对名字集合与 manifest 尺寸
        self.manifests: dict[str, dict] = {}
        for m in oci.get("manifests") or []:
            ann = m.get("annotations") or {}
            full = ann.get("io.containerd.image.name") or ""
            tag = ann.get("org.opencontainers.image.ref.name") or ""
            key = normalize_name(full or f"{full}:{tag}")
            self.manifests[key] = {"digest": m.get("digest", ""), "size": m.get("size", 0)}

    def resolve(self, spec: str) -> dict:
        key = normalize_name(spec)
        if key in self.entries:
            return self.entries[key]
        short = key.split(":", 1)[0]
        cands = [
            k
            for k in self.entries
            if k.split(":", 1)[0] == short or k.split(":", 1)[0].endswith("/" + short)
        ]
        cands.sort()
        if len(cands) == 1:
            return self.entries[cands[0]]
        if not cands:
            raise ExtractError(
                f"包内没有镜像 {spec!r}。可用 --list 查看全部 "
                f"{len(self.entries)} 个镜像名"
            )
        raise ExtractError(f"{spec!r} 匹配到多个镜像，请写全名：{cands}")

    def blob(self, digest: str, image: str) -> tuple[int, int]:
        key = digest[len("sha256:") :] if digest.startswith("sha256:") else digest
        loc = self.walker.blobs.get(key)
        if loc is None:
            raise ExtractError(
                f"{image} 引用的 blob {key[:16]}… 不在归档成员索引里，拒绝继续"
            )
        return loc


def build_index(
    remote: Remote, cache_path: str | None = None, refresh: bool = False
) -> ImageIndex:
    total = remote.size()
    log(f"对象总长 {total} B（{human(total)}）")
    log("扫描包尾元数据…")
    tail = scan_tail(remote, ("index.json", "manifest.json", "oci-layout", "repositories"))
    for name, loc in sorted(tail.items()):
        log(f"  {name:<14} @ {loc[0]:>13} B，{loc[1]} B")

    try:
        oci = json.loads(read_member(remote, tail["index.json"]))
    except json.JSONDecodeError as exc:
        raise ExtractError(f"包尾 index.json 不是合法 JSON：{exc}") from exc
    try:
        docker = json.loads(read_member(remote, tail["manifest.json"]))
    except json.JSONDecodeError as exc:
        raise ExtractError(f"包尾 manifest.json 不是合法 JSON：{exc}") from exc
    if not isinstance(docker, list) or not docker:
        raise ExtractError("manifest.json 结构不是 docker-archive 的条目数组")
    if oci.get("schemaVersion") != 2:
        raise ExtractError(f"index.json 的 schemaVersion 异常：{oci.get('schemaVersion')!r}")
    docker_names = {normalize_name(t) for e in docker for t in (e.get("RepoTags") or [])}
    oci_names = set()
    for m in oci.get("manifests") or []:
        ann = m.get("annotations") or {}
        full = ann.get("io.containerd.image.name") or ""
        ref = ann.get("org.opencontainers.image.ref.name") or ""
        if full:
            oci_names.add(normalize_name(full if ":" in full.rsplit("/", 1)[-1] else f"{full}:{ref}"))
        if not str(m.get("digest", "")).startswith("sha256:") or not m.get("size"):
            raise ExtractError(f"index.json 里有 descriptor 缺少 digest/size：{m}")
    only_oci = sorted(oci_names - docker_names)
    only_docker = sorted(docker_names - oci_names)
    if only_oci or only_docker or len(oci.get("manifests") or []) != len(docker):
        raise ExtractError(
            "index.json 与 manifest.json 的镜像集合不一致："
            f"仅 OCI {only_oci[:2]}，仅 docker {only_docker[:2]}，"
            f"计数 {len(oci.get('manifests') or [])} vs {len(docker)}"
        )
    log(f"  两个索引一致：{len(docker_names)} 个镜像名")
    names = [normalize_name(t) for e in docker for t in (e.get("RepoTags") or [])]
    dupes = {n for n in names if names.count(n) > 1}
    if dupes:
        raise ExtractError(f"manifest.json 里出现重复镜像名：{sorted(dupes)[:3]}")
    log(f"  index.json：{len(oci.get('manifests') or [])} 个 manifest")
    log(f"  manifest.json：{len(docker)} 个镜像条目")

    expected: dict[str, int] = {}
    for entry in docker:
        for digest, src in (entry.get("LayerSources") or {}).items():
            if src.get("size"):
                expected[digest.split(":")[-1]] = src["size"]
    for m in oci.get("manifests") or []:
        if m.get("size"):
            expected[m.get("digest", "").split(":")[-1]] = m["size"]
    log(f"  metadata 里记录了 {len(expected)} 个 blob 的真实尺寸")

    walker = TarWalker(remote, expected)
    walker.total = total
    if cache_path and not refresh and os.path.exists(cache_path):
        try:
            with open(cache_path, encoding="utf-8") as fh:
                cache = json.load(fh)
            if (
                cache.get("version") == INDEX_CACHE_VERSION
                and cache.get("url") == remote.url
                and cache.get("total") == total
            ):
                walker.members = {k: (v[0], v[1]) for k, v in cache["members"].items()}
                walker.blobs = {k: (v[0], v[1]) for k, v in cache["blobs"].items()}
                log(
                    f"  复用索引缓存 {cache_path}：{len(walker.members)} 个成员"
                    f"（建于 {cache.get('built_at', '?')}）"
                )
                return ImageIndex(oci, docker, walker)
            log(f"  索引缓存 {cache_path} 与当前对象不匹配（url 或总长变了），重建")
        except (OSError, ValueError, KeyError, IndexError, TypeError) as exc:
            log(f"  索引缓存 {cache_path} 不可用（{exc}），重建")

    log("沿成员头游走归档（只读 512 B 头 + 按 size 跳过数据）…")
    walker.walk()
    if cache_path:
        try:
            os.makedirs(os.path.dirname(os.path.abspath(cache_path)), exist_ok=True)
            with open(cache_path, "w", encoding="utf-8") as fh:
                json.dump(
                    {
                        "version": INDEX_CACHE_VERSION,
                        "url": remote.url,
                        "total": total,
                        "built_at": time.strftime("%Y-%m-%dT%H:%M:%S"),
                        "members": {k: list(v) for k, v in walker.members.items()},
                        "blobs": {k: list(v) for k, v in walker.blobs.items()},
                    },
                    fh,
                )
            log(f"  索引已缓存到 {cache_path}")
        except OSError as exc:
            log(f"  ! 索引缓存写入失败（{exc}），本次继续")
    return ImageIndex(oci, docker, walker)


# ---------------------------------------------------------------- 计划与校验


def plan(index: ImageIndex, images: list[dict]) -> tuple[list[dict], int]:
    """为每个镜像算出 config/layer 的位置与大小，并做共享层去重统计。"""
    seen: dict[str, str] = {}
    plan_rows = []
    total_unique = 0
    for image in images:
        manifest = index.manifests.get(normalize_name(image["name"])) or {}
        cfg_loc = index.blob(image["config"], image["name"])
        rows = []
        for i, layer in enumerate(image["layers"], 1):
            digest = layer["digest"]
            loc = index.blob(digest, image["name"])
            header_size = loc[1]
            if layer["size"] and header_size != layer["size"]:
                raise ExtractError(
                    f"{image['name']} 第 {i} 层大小不一致：manifest 说 {layer['size']} B，"
                    f"归档成员说 {header_size} B"
                )
            shared = digest in seen
            if not shared:
                total_unique += header_size
            rows.append(
                {
                    "index": i,
                    "digest": digest,
                    "size": header_size,
                    "offset": loc[0],
                    "shared_with": seen.get(digest),
                    "shared": shared,
                }
            )
            seen.setdefault(digest, image["name"])
        total_unique += cfg_loc[1]
        plan_rows.append(
            {
                "image": image,
                "manifest": {
                    "digest": manifest.get("digest", ""),
                    "size": manifest.get("size", 0),
                },
                "config": {"digest": image["config"], "size": cfg_loc[1], "offset": cfg_loc[0]},
                "layers": rows,
            }
        )
    return plan_rows, total_unique


def print_plan(rows: list[dict], total_unique: int, remote: Remote) -> None:
    for row in rows:
        image = row["image"]
        layers_bytes = sum(l["size"] for l in row["layers"])
        log("")
        log(f"{image['name']}")
        mf = row.get("manifest") or {}
        log(
            f"  manifest {mf.get('digest', '?')[:19]}…  {human(mf.get('size', 0)):>10}"
            f"  （OCI manifest，docker load 不需要，不下载）"
        )
        log(
            f"  config  {row['config']['digest'][:19]}…  {human(row['config']['size']):>10}"
            f"  @ {row['config']['offset']}"
        )
        for layer in row["layers"]:
            note = f"  （与 {layer['shared_with']} 共享，不重复下载）" if layer["shared"] else ""
            log(
                f"  layer {layer['index']}/{len(row['layers'])}"
                f"  {layer['digest'][:19]}…  {human(layer['size']):>10}"
                f"  @ {layer['offset']}{note}"
            )
        log(
            f"  该镜像 layer+config 合计 {human(layers_bytes + row['config']['size'])}"
        )
    log("")
    log(f"去重后需下载 {human(total_unique)}（{total_unique} B）")
    log(
        f"按 {ASSUMED_MBPS:.0f} MB/s 估算约需 "
        f"{total_unique / (ASSUMED_MBPS * 1e6) / 60:.1f} 分钟（实际以实测为准）"
    )
    log(f"索引游走本身只读了 {human(remote.downloaded)} 的头字节")


def check_disk(outdir: str, needed: int, factor: float, force: bool) -> None:
    os.makedirs(outdir, exist_ok=True)
    free = shutil.disk_usage(outdir).free
    log("")
    log(f"输出目录 {outdir}：可用 {human(free)}，目标体积 {human(needed)}")
    if free < needed * factor:
        msg = (
            f"剩余空间 {human(free)} 不足目标体积的 {factor:g} 倍"
            f"（需要 {human(int(needed * factor))}）"
        )
        if not force:
            raise ExtractError(msg + "；腾出空间或加 --force 强制执行")
        log(f"  ! {msg}，--force 已指定，继续")


def verify_digest(path: str, expect: str, what: str) -> None:
    hasher = hashlib.sha256()
    with open(path, "rb") as fh:
        for block in iter(lambda: fh.read(CHUNK), b""):
            hasher.update(block)
    got = hasher.hexdigest()
    if got != expect:
        raise ExtractError(f"{what} sha256 校验失败：期望 {expect}，实际 {got}")


class Spool:
    """按 digest 缓存的本地 blob 暂存区，保证共享层只下载一次。"""

    def __init__(self, remote: Remote, path: str, keep: bool) -> None:
        self.remote = remote
        self.path = path
        self.keep = keep
        os.makedirs(path, exist_ok=True)

    def key(self, digest: str) -> str:
        return digest.split("sha256:")[-1]

    def get(self, digest: str, loc: tuple[int, int], what: str) -> str:
        path = os.path.join(self.path, self.key(digest))
        size = loc[1]
        if os.path.exists(path) and os.path.getsize(path) == size:
            verify_digest(path, self.key(digest), what + "（缓存）")
            return path
        started = time.time()
        got, written = self.remote.save(loc[0] + BLOCK, size, path)
        if written != size:
            raise ExtractError(f"{what} 只下载到 {written}/{size} B")
        if got != self.key(digest):
            os.unlink(path)
            raise ExtractError(f"{what} sha256 校验失败：期望 {self.key(digest)}，实际 {got}")
        elapsed = max(time.time() - started, 1e-6)
        log(
            f"    ↓ {what} {human(size)}  {elapsed:.1f}s"
            f"（{size / elapsed / 1e6:.1f} MB/s）"
        )
        return path

    def cleanup(self) -> None:
        if not self.keep:
            shutil.rmtree(self.path, ignore_errors=True)


def write_docker_archive(
    image: dict, row: dict, spool: Spool, out_path: str
) -> int:
    """写 docker-archive：manifest.json + <config>.json + <layerhex>/layer.tar。"""
    tmp = out_path + ".part"
    entries = []
    layer_names = []
    for layer in row["layers"]:
        layer_names.append(f"{layer['digest'].split('sha256:')[-1]}/layer.tar")
    config_name = f"{image['config'].split('sha256:')[-1]}.json"
    entries.append(
        {
            "Config": config_name,
            "RepoTags": [image["name"]],
            "Layers": layer_names,
        }
    )
    manifest_bytes = json.dumps(entries, indent=1).encode()

    try:
        with tarfile.open(tmp, "w", format=tarfile.PAX_FORMAT) as tf:
            info = tarfile.TarInfo("manifest.json")
            info.size = len(manifest_bytes)
            info.mtime = int(time.time())
            tf.addfile(info, io.BytesIO(manifest_bytes))

            for name, digest, loc, kind in [
                (config_name, image["config"], (row["config"]["offset"], row["config"]["size"]), "config")
            ] + [
                (
                    f"{layer['digest'].split('sha256:')[-1]}/layer.tar",
                    layer["digest"],
                    (layer["offset"], layer["size"]),
                    f"{image['name']} layer {layer['index']}",
                )
                for layer in row["layers"]
            ]:
                path = spool.get(digest, loc, kind)
                info = tarfile.TarInfo(name)
                info.size = loc[1]
                info.mtime = int(time.time())
                with open(path, "rb") as fh:
                    tf.addfile(info, fh)
        size = os.path.getsize(tmp)
        os.replace(tmp, out_path)
        return size
    except BaseException:
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise


# ---------------------------------------------------------------- main


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(
        description="从 OBS 的 Terminal-Bench OCI 归档按需抽取镜像（HTTP Range，不下载整包）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    ap.add_argument("--url", default=DEFAULT_URL, help="源归档地址（默认 Terminal-Bench 2）")
    ap.add_argument("--only", help="要抽取的镜像，逗号分隔，例如 alexgshaw/compile-compcert:20251031")
    ap.add_argument("--all", action="store_true", help="抽取包内全部镜像（注意磁盘）")
    ap.add_argument("--list", action="store_true", help="只列出包内镜像名")
    ap.add_argument("--outdir", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "images"))
    ap.add_argument("--out", help="显式指定产物 tar 路径（只允许配一个镜像）")
    ap.add_argument("--merge", action="store_true", help="把多个镜像写进同一个 tar")
    ap.add_argument("--dry-run", action="store_true", help="只打印索引与预计大小，不下载 blob")
    ap.add_argument("--spool", help="blob 暂存目录（默认 <outdir>/.blob-spool）")
    ap.add_argument("--keep-spool", action="store_true", help="保留暂存目录，便于下次复用已下载层")
    ap.add_argument("--free-factor", type=float, default=2.0, help="磁盘保护倍数（默认 2）")
    ap.add_argument("--force", action="store_true", help="无视磁盘保护")
    ap.add_argument("--retries", type=int, default=3, help="Range 分块失败重试次数（默认 3）")
    ap.add_argument(
        "--index-cache",
        help="成员索引缓存文件（默认 <outdir>/obs-index.json，命中时可跳过整遍游走）",
    )
    ap.add_argument("--refresh-index", action="store_true", help="忽略索引缓存，重新游走")
    ap.add_argument("--report", help="把本次实测结果写成 JSON 报告")
    args = ap.parse_args(argv)

    if not (args.only or args.all or args.list):
        ap.error("需要 --only / --all / --list 之一")
    outdir = os.path.abspath(args.outdir)
    started = time.time()
    remote = Remote(args.url, retries=args.retries)
    cache_path = os.path.abspath(args.index_cache or os.path.join(outdir, "obs-index.json"))
    index = build_index(remote, cache_path, args.refresh_index)
    index_seconds = time.time() - started
    log(
        f"索引建立用时 {index_seconds:.1f}s，累计读过 {human(remote.downloaded)}"
        f"（{remote.requests} 个 Range 请求）"
    )

    if args.list:
        for name in sorted(index.entries):
            print(name)
        return 0

    if args.all:
        images = [index.entries[k] for k in sorted(index.entries)]
    else:
        images = []
        for spec in [s for s in args.only.split(",") if s.strip()]:
            image = index.resolve(spec)
            if image not in images:
                images.append(image)
    if not images:
        raise ExtractError("没有选中任何镜像")

    rows, total_unique = plan(index, images)
    print_plan(rows, total_unique, remote)
    check_disk(outdir, total_unique, args.free_factor, args.force)
    if args.dry_run:
        log("")
        log("--dry-run：只打印计划，不下载任何 blob")
        return 0

    merge = args.merge or (bool(args.out) and len(rows) > 1)
    if args.out and len(rows) > 1 and not merge:
        raise ExtractError("--out 只能配一个镜像；多个镜像用 --merge 或省略 --out")
    spool = Spool(remote, os.path.abspath(args.spool or os.path.join(outdir, ".blob-spool")), args.keep_spool)

    download_before = remote.downloaded
    products = []
    try:
        if merge:
            out_path = os.path.abspath(args.out or os.path.join(outdir, "tb-selected-images.tar"))
            log("")
            log(f"写入 {out_path}（{len(rows)} 个镜像，单个 tar）…")
            size = write_merged(rows, spool, out_path)
            products.append({"path": out_path, "size": size, "images": [r["image"]["name"] for r in rows]})
        else:
            for row in rows:
                image = row["image"]
                task = image["name"].split(":")[0].split("/")[-1]
                tag = image["name"].split(":")[-1]
                out_path = os.path.abspath(args.out or os.path.join(outdir, f"{task}-{tag}.tar"))
                log("")
                log(f"写入 {out_path}…")
                size = write_docker_archive(image, row, spool, out_path)
                log(f"  完成 {human(size)}")
                products.append({"path": out_path, "size": size, "images": [image["name"]]})
    finally:
        spool.cleanup()

    elapsed = time.time() - started
    downloaded = remote.downloaded - download_before
    log("")
    log("=" * 68)
    for p in products:
        log(f"产物 {p['path']}  {human(p['size'])}  → docker load -i {p['path']}")
    log(f"本次下载 blob 数据 {human(downloaded)}（{downloaded} B），索引头字节 {human(download_before)}")
    log(f"总耗时 {elapsed:.1f}s；下载平均速率 {downloaded / max(elapsed, 1e-6) / 1e6:.2f} MB/s")
    if args.report:
        report = {
            "url": args.url,
            "images": [r["image"]["name"] for r in rows],
            "index_seconds": round(index_seconds, 2),
            "elapsed_seconds": round(elapsed, 2),
            "index_bytes": download_before,
            "downloaded_bytes": downloaded,
            "unique_blob_bytes": total_unique,
            "products": products,
            "layers": [
                {
                    "image": r["image"]["name"],
                    "config_bytes": r["config"]["size"],
                    "layer_count": len(r["layers"]),
                    "layers": [
                        {"digest": l["digest"], "size": l["size"], "shared_with": l["shared_with"]}
                        for l in r["layers"]
                    ],
                }
                for r in rows
            ],
        }
        with open(args.report, "w", encoding="utf-8") as fh:
            json.dump(report, fh, indent=1, ensure_ascii=False)
        log(f"报告已写入 {args.report}")
    return 0


def write_merged(rows: list[dict], spool: Spool, out_path: str) -> int:
    tmp = out_path + ".part"
    manifest = []
    layer_names: dict[str, str] = {}
    for row in rows:
        names = []
        for layer in row["layers"]:
            name = f"{layer['digest'].split('sha256:')[-1]}/layer.tar"
            layer_names[layer["digest"]] = name
            names.append(name)
        manifest.append(
            {
                "Config": f"{row['image']['config'].split('sha256:')[-1]}.json",
                "RepoTags": [row["image"]["name"]],
                "Layers": names,
            }
        )
    payload = json.dumps(manifest, indent=1).encode()
    try:
        with tarfile.open(tmp, "w", format=tarfile.PAX_FORMAT) as tf:
            info = tarfile.TarInfo("manifest.json")
            info.size = len(payload)
            info.mtime = int(time.time())
            tf.addfile(info, io.BytesIO(payload))
            written: set[str] = set()
            for row in rows:
                cfg = row["config"]
                if cfg["digest"] not in written:
                    name = f"{row['image']['config'].split('sha256:')[-1]}.json"
                    path = spool.get(cfg["digest"], (cfg["offset"], cfg["size"]), "config")
                    info = tarfile.TarInfo(name)
                    info.size = cfg["size"]
                    info.mtime = int(time.time())
                    with open(path, "rb") as fh:
                        tf.addfile(info, fh)
                    written.add(cfg["digest"])
                for layer in row["layers"]:
                    if layer["digest"] in written:
                        continue
                    path = spool.get(
                        layer["digest"],
                        (layer["offset"], layer["size"]),
                        f"{row['image']['name']} layer {layer['index']}",
                    )
                    info = tarfile.TarInfo(layer_names[layer["digest"]])
                    info.size = layer["size"]
                    info.mtime = int(time.time())
                    with open(path, "rb") as fh:
                        tf.addfile(info, fh)
                    written.add(layer["digest"])
        size = os.path.getsize(tmp)
        os.replace(tmp, out_path)
        return size
    except BaseException:
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1:]))
    except ExtractError as exc:
        log(f"错误：{exc}")
        sys.exit(1)
    except KeyboardInterrupt:
        log("已中断")
        sys.exit(130)
