#!/usr/bin/env python3
"""渲染 README 用的两张对比图，中英文各一份。

数据来自 docs/benchmark.md 与 docs/resource-usage.md；改数值后重跑本脚本：

    python3 scripts/gen-readme-charts.py

输出（英文为默认版，中文加 .zh-CN 后缀，深色版加 .dark 后缀）：

    docs/assets/logo.svg
    docs/assets/size-memory.svg          docs/assets/size-memory.dark.svg
    docs/assets/size-memory.zh-CN.svg    docs/assets/size-memory.zh-CN.dark.svg
    docs/assets/architecture.svg         docs/assets/architecture.dark.svg
    docs/assets/architecture.zh-CN.svg   docs/assets/architecture.zh-CN.dark.svg

深色版在 README 里由 <picture> 按 GitHub 页面主题选，不靠 img 内部的 media query。
"""

import pathlib

ASSETS = pathlib.Path(__file__).resolve().parent.parent / "docs" / "assets"

SANS = (
    "'PingFang SC','Hiragino Sans GB','Microsoft YaHei',"
    "'Noto Sans CJK SC',system-ui,-apple-system,sans-serif"
)
MONO = "ui-monospace,SFMono-Regular,Menlo,Consolas,monospace"
PLATE_TOP = "#151628"
PLATE_BOTTOM = "#0B0C12"

# 底色、圆角、阴影只能画在 SVG 自己身上：GitHub 会把 README 里的 style/class 全剥掉，
# 还会把 <img> 的 style 覆写成 max-width:100%（实测 api.github.com/markdown）。
# 阴影要 filter 画，四周必须留出 SHADOW_PAD，否则被 viewBox 边界裁掉。
SHADOW_PAD = 20
CARD_FILTER = (
    '<filter id="card" x="-14%" y="-14%" width="128%" height="132%">'
    '<feDropShadow dx="0" dy="5" stdDeviation="7" flood-color="#0B0C12" flood-opacity="0.2"/>'
    "</filter>"
)

# 两张图各出浅、深两份文件，由 README 里的 <picture> 按 GitHub 页面主题选。
# 不能用 img 内部的 prefers-color-scheme：它跟的是操作系统设置，不是页面主题。
THEMES = {
    "light": {
        "bg": "#F6F7FB",
        "ink": "#3d4650",
        "muted": "#6e7781",
        "faint": "#8b949e",
        "brand": "#6B50FF",
        "bar": "#64748b",
        "box": ("#6B50FF", "0.06"),
        "boxline": ("#6B50FF", "0.45"),
        "dash": "#a9b0ba",
        "smuted": "#6e7781",
    },
    "dark": {
        "bg": "#161B22",
        "ink": "#E6EDF3",
        "muted": "#8B949E",
        "faint": "#6E7781",
        "brand": "#9B87FF",
        "bar": "#7D8590",
        "box": ("#9B87FF", "0.12"),
        "boxline": ("#9B87FF", "0.55"),
        "dash": "#6E7781",
        "smuted": "#8B949E",
    },
}


def theme_style(theme):
    c = THEMES[theme]
    box_fill, box_op = c["box"]
    line, line_op = c["boxline"]
    return (
        "<style>\n"
        f".bg{{fill:{c['bg']}}}\n"
        f".ink{{fill:{c['ink']}}}\n"
        f".muted{{fill:{c['muted']}}}\n"
        f".faint{{fill:{c['faint']}}}\n"
        f".brand{{fill:{c['brand']}}}\n"
        f".bar{{fill:{c['bar']}}}\n"
        f".box{{fill:{box_fill};fill-opacity:{box_op}}}\n"
        f".boxline{{stroke:{line};stroke-opacity:{line_op}}}\n"
        f".dash{{stroke:{c['dash']}}}\n"
        f".s-muted{{stroke:{c['smuted']}}}\n"
        "</style>"
    )


def plate(width, height, radius=22):
    """logo 的深色底板。

    字标的青绿在白底只有 1.25:1，等于三分之一凭空消失；换成能同时满足两个主题的暗青，
    深色页面上又会发灰、丢掉霓虹感。所以只有深色表面能同时成立：浅色页面看到一块刻意的
    深色卡片，深色页面上底板与页面几乎同色，字标看起来仍然是浮着的。
    不加描边：底板的边界交给圆角和阴影，线条会把字标框住。
    """
    return (
        f'<defs>{CARD_FILTER}<linearGradient id="plate" x1="0" y1="0" x2="0" y2="1">'
        f'<stop offset="0%" stop-color="{PLATE_TOP}"/>'
        f'<stop offset="100%" stop-color="{PLATE_BOTTOM}"/></linearGradient></defs>\n'
        f'<rect width="{width}" height="{height}" rx="{radius}" fill="url(#plate)" '
        f'filter="url(#card)" shape-rendering="geometricPrecision"/>'
    )


# 竞品数据是第三方 Linux 基准，egent 为本机 macOS/arm64 实测。
SIZE_ROWS = [("egent", 24, 62), ("Codex CLI", 178, 339), ("Claude Code", 240, 219)]

SIZE_TEXT = {
    "en": {
        "subtitle": "Idle memory and install size — shorter is better; egent is the release build",
        "memory": "Idle memory (footprint, MB)",
        "install": "Install size (MB)",
        "aria": "egent idle memory and install size versus Codex CLI and Claude Code",
        "foot": [
            "egent uses about 1/10 the idle memory of Claude Code and 1/7 of Codex CLI; its install size is 1/3.5 and 1/5.5 of theirs.",
            "Memory is phys_footprint (≈ Linux PSS); both columns are directly comparable.",
            "egent: -trimpath -ldflags &quot;-s -w&quot;, macOS/arm64. Competitors: third-party Linux startup benchmark.",
            "Data and version snapshots: docs/benchmark.md.",
        ],
    },
    "zh": {
        "subtitle": "空闲内存与安装体积，越短越好；egent 为发布口径二进制",
        "memory": "空闲内存（footprint，MB）",
        "install": "安装体积（MB）",
        "aria": "egent 与 Codex CLI、Claude Code 的空闲内存和安装体积对比",
        "foot": [
            "egent 空闲内存约为 Claude Code 的 1/10、Codex CLI 的 1/7，安装体积为其 1/3.5 与 1/5.5。",
            "口径：空闲内存取 phys_footprint（≈ Linux PSS）；egent 以 -trimpath -ldflags &quot;-s -w&quot; 构建，实测于 macOS/arm64；",
            "竞品数据来自第三方 Linux 启动基准，两列可直接横比。数据与版本快照见 docs/benchmark.md。",
        ],
    },
}

ARCH_TEXT = {
    "en": {
        "title": "Layered architecture: dependencies point one way",
        "subtitle": "The core knows only domain interfaces; everything else is replaceable",
        "aria": "egent layered architecture: entry points, assembly, core, domain and implementations",
        "terminal": ("Terminal UI", "ui/tui"),
        "headless": ("Headless", "ui/headless"),
        "cli": ("CLI", "main.go · cli/"),
        "assembly": ("Assembly", "app/: injects implementations, no business logic"),
        "runtime": ("runtime/", "sessions and turns"),
        "agent": ("agent/", "ReAct loop"),
        "contextmgr": ("contextmgr/", "budget and compaction"),
        "domain": ("domain/", "models and interfaces, depends on nothing"),
        "inject": "inject",
        "interfaces": "interfaces only",
        "impl_title": "Implementations",
        "foot": [
            "domain depends on no implementation; agent, runtime and contextmgr use domain interfaces only.",
            "Provider SDKs, SQLite, the terminal UI and OTel stay in their own packages, injected by app/.",
        ],
    },
    "zh": {
        "title": "分层架构：依赖只朝一个方向",
        "subtitle": "核心执行层只认 domain 的接口，其余都是可替换的实现",
        "aria": "egent 分层架构：入口、装配、核心执行层、领域层与具体实现",
        "terminal": ("终端界面", "ui/tui"),
        "headless": ("无头入口", "ui/headless"),
        "cli": ("命令行", "main.go · cli/"),
        "assembly": ("装配", "app/：把实现注入核心，不含业务逻辑"),
        "runtime": ("runtime/", "会话与轮次"),
        "agent": ("agent/", "ReAct 循环"),
        "contextmgr": ("contextmgr/", "预算与压缩"),
        "domain": ("domain/", "领域模型与接口，不依赖任何实现"),
        "inject": "注入",
        "interfaces": "只依赖领域接口",
        "impl_title": "具体实现",
        "foot": [
            "依赖单向：domain 不依赖任何实现，agent、runtime、contextmgr 只用领域接口；",
            "提供商 SDK、SQLite、终端 UI、OTel 都待在各自实现包里，由 app/ 装配注入。",
        ],
    },
}


LOGO_LINES = [
    "███████╗ ██████╗ ███████╗███╗   ██╗████████╗",
    "██╔════╝██╔════╝ ██╔════╝████╗  ██║╚══██╔══╝",
    "█████╗  ██║  ███╗█████╗  ██╔██╗ ██║   ██║",
    "██╔══╝  ██║   ██║██╔══╝  ██║╚██╗██║   ██║",
    "███████╗╚██████╔╝███████╗██║ ╚████║   ██║",
    "╚══════╝ ╚═════╝ ╚══════╝╚═╝  ╚═══╝   ╚═╝",
]
# 与 TUI 欢迎页同一套配色：紫蓝 → 品红 → 青绿，每两行一档。
LOGO_COLORS = ["#6B50FF", "#6B50FF", "#FF60FF", "#FF60FF", "#68FFD6", "#68FFD6"]


def logo_svg():
    """把字符字标按格子画成矢量，不依赖任何字体的字符宽度。

    终端字标由 █ 与框线字符组成，直接当文本渲染时，字体缺失回落会让列错位，
    这里按单元格把每个字符还原成矩形和线段：█ 是整格，═ ║ 是中线，
    ╔ ╗ ╚ ╝ 是两条半线。字符高宽比按终端取 1:1.85。
    """
    cell_w, cell_h, pad = 13, 24, 32
    stroke = round(cell_w * 0.24, 1)
    cols = max(len(line) for line in LOGO_LINES)
    width = round(cols * cell_w + pad * 2)
    height = round(len(LOGO_LINES) * cell_h + pad * 2)

    halves = {
        "╔": (0.5, 1.0, 0.5, 1.0),
        "╗": (0.0, 0.5, 0.5, 1.0),
        "╚": (0.5, 1.0, 0.0, 0.5),
        "╝": (0.0, 0.5, 0.0, 0.5),
    }

    rows = []
    for row, line in enumerate(LOGO_LINES):
        rects, lines = [], []
        y = pad + row * cell_h
        for col, char in enumerate(line):
            x = pad + col * cell_w
            if char == "█":
                rects.append(f'<rect x="{x}" y="{y}" width="{cell_w}" height="{cell_h}"/>')
            elif char == "═":
                lines.append(
                    f'<line x1="{x}" y1="{y + cell_h / 2}" x2="{x + cell_w}" y2="{y + cell_h / 2}"/>'
                )
            elif char == "║":
                lines.append(
                    f'<line x1="{x + cell_w / 2}" y1="{y}" x2="{x + cell_w / 2}" y2="{y + cell_h}"/>'
                )
            elif char in halves:
                hx1, hx2, vy1, vy2 = halves[char]
                lines.append(
                    f'<line x1="{x + cell_w * hx1}" y1="{y + cell_h / 2}" '
                    f'x2="{x + cell_w * hx2}" y2="{y + cell_h / 2}"/>'
                )
                lines.append(
                    f'<line x1="{x + cell_w / 2}" y1="{y + cell_h * vy1}" '
                    f'x2="{x + cell_w / 2}" y2="{y + cell_h * vy2}"/>'
                )
        color = LOGO_COLORS[min(row, len(LOGO_COLORS) - 1)]
        group = "".join(rects)
        group += (
            f'<g stroke="{color}" stroke-width="{stroke}" stroke-linecap="butt">'
            + "".join(lines)
            + "</g>"
            if lines
            else ""
        )
        rows.append(f'<g fill="{color}">{group}</g>')

    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width + 2 * SHADOW_PAD}" '
        f'height="{height + 2 * SHADOW_PAD}" '
        f'viewBox="{-SHADOW_PAD} {-SHADOW_PAD} {width + 2 * SHADOW_PAD} {height + 2 * SHADOW_PAD}" '
        f'shape-rendering="crispEdges" role="img" aria-label="egent">\n'
        + plate(width, height)
        + "\n"
        + "\n".join(rows)
        + "\n</svg>\n"
    )


def size_svg(lang, theme):
    text = SIZE_TEXT[lang]
    width, height = 1040, 512  # 脚注最后一行基线在 484，留出圆角底的边距
    head = f'''<svg xmlns="http://www.w3.org/2000/svg" width="{width + 2 * SHADOW_PAD}" height="{height + 2 * SHADOW_PAD}" viewBox="{-SHADOW_PAD} {-SHADOW_PAD} {width + 2 * SHADOW_PAD} {height + 2 * SHADOW_PAD}" role="img" aria-label="{text["aria"]}">
<defs>
<linearGradient id="egent" x1="0" y1="0" x2="1" y2="0">
<stop offset="0%" stop-color="#6B50FF"/>
<stop offset="100%" stop-color="#FF60FF"/>
</linearGradient>
{theme_style(theme)}
{CARD_FILTER}
</defs>
<rect class="bg" width="{width}" height="{height}" rx="24" filter="url(#card)"/>
<g font-family="{SANS}">
<text x="40" y="52" font-size="24" font-weight="600" class="brand">egent vs Codex CLI vs Claude Code</text>
<text x="40" y="80" font-size="16" class="muted">{text["subtitle"]}</text>
'''
    body = []
    for index, (x0, title, key, scale_max) in enumerate(
        ((40, text["memory"], 1, 240), (552, text["install"], 2, 339))
    ):
        del index
        body.append(f'<text x="{x0}" y="128" font-size="16" class="muted">{title}</text>')
        for i, row in enumerate(SIZE_ROWS):
            name, value = row[0], row[key]
            cy = 190 + i * 78
            bar = max(6, round(value / scale_max * 250, 1))
            bx = x0 + 125
            bar_fill = 'fill="url(#egent)"' if name == "egent" else 'class="bar"'
            weight = ' font-weight="600"' if name == "egent" else ""
            label_cls = "brand" if name == "egent" else "ink"
            body.append(
                f'<text x="{x0}" y="{cy + 6}" font-size="18" class="{label_cls}"{weight}>{name}</text>'
            )
            body.append(
                f'<rect x="{bx}" y="{cy - 15}" width="{bar}" height="30" rx="6" {bar_fill}/>'
            )
            body.append(
                f'<text x="{bx + bar + 12}" y="{cy + 6}" font-size="17" class="ink">{value} MB</text>'
            )
    for i, line in enumerate(text["foot"]):
        body.append(f'<text x="40" y="{424 + i * 20}" font-size="13" class="faint">{line}</text>')
    return head + "\n".join(body) + "\n</g>\n</svg>\n"


def arch_svg(lang, theme):
    text = ARCH_TEXT[lang]
    width, height = 1000, 540

    def box(x, y, w, h, title, sub="", mono=False, emphasis=False):
        if emphasis:
            rect_attrs = 'fill="url(#brand)" stroke="none"'
            title_attrs = sub_attrs = 'fill="#ffffff"'
        else:
            rect_attrs = 'class="box boxline" stroke-width="1.5"'
            title_attrs, sub_attrs = 'class="ink"', 'class="muted"'
        sub_font = MONO if mono else SANS
        out = [f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="10" {rect_attrs}/>']
        cx = x + w / 2
        if sub:
            out.append(
                f'<text x="{cx}" y="{y + h / 2 - 5}" font-size="15" font-weight="600" '
                f'{title_attrs} text-anchor="middle">{title}</text>'
            )
            out.append(
                f'<text x="{cx}" y="{y + h / 2 + 16}" font-size="12" font-family="{sub_font}" '
                f'{sub_attrs} text-anchor="middle">{sub}</text>'
            )
        else:
            out.append(
                f'<text x="{cx}" y="{y + h / 2 + 6}" font-size="15" font-weight="600" '
                f'{title_attrs} text-anchor="middle">{title}</text>'
            )
        return "\n".join(out)

    def arrow(x, y1, y2, label=""):
        out = [
            f'<line x1="{x}" y1="{y1}" x2="{x}" y2="{y2 - 8}" class="s-muted" '
            f'stroke-width="1.5" marker-end="url(#tip)"/>'
        ]
        if label:
            out.append(
                f'<text x="{x + 12}" y="{(y1 + y2) / 2 + 4}" font-size="12" class="faint">{label}</text>'
            )
        return "\n".join(out)

    parts = [
        box(40, 100, 200, 62, *text["terminal"], mono=True),
        box(270, 100, 200, 62, *text["headless"], mono=True),
        box(500, 100, 200, 62, *text["cli"], mono=True),
        arrow(370, 162, 190),
        box(40, 190, 660, 58, *text["assembly"]),
        arrow(370, 248, 276, text["inject"]),
        box(40, 276, 200, 78, *text["runtime"]),
        box(270, 276, 200, 78, *text["agent"]),
        box(500, 276, 200, 78, *text["contextmgr"]),
    ]
    for x1, x2 in ((240, 270), (470, 500)):
        parts.append(
            f'<line x1="{x1 + 4}" y1="315" x2="{x2 - 6}" y2="315" class="s-muted" '
            f'stroke-width="1.5" marker-end="url(#tip)"/>'
        )
    parts.append(arrow(370, 354, 382, text["interfaces"]))
    parts.append(box(40, 382, 660, 62, *text["domain"], emphasis=True))
    parts.append(
        f'<rect x="740" y="100" width="220" height="252" rx="10" fill="none" '
        f'class="dash" stroke-width="1.5" stroke-dasharray="6 5"/>'
    )
    parts.append(
        f'<text x="850" y="130" font-size="14" font-weight="600" class="muted" '
        f'text-anchor="middle">{text["impl_title"]}</text>'
    )
    for i, name in enumerate(
        ("llm/", "tools/", "mcp/", "skills/", "storage/sqlite/", "observability/")
    ):
        parts.append(
            f'<text x="850" y="{160 + i * 32}" font-size="13" font-family="{MONO}" '
            f'class="faint" text-anchor="middle">{name}</text>'
        )
    parts.append(
        f'<line x1="740" y1="219" x2="712" y2="219" class="s-muted" stroke-width="1.5" '
        f'marker-end="url(#tip)"/>'
    )
    for i, line in enumerate(text["foot"]):
        parts.append(f'<text x="40" y="{484 + i * 22}" font-size="13" class="faint">{line}</text>')

    head = f'''<svg xmlns="http://www.w3.org/2000/svg" width="{width + 2 * SHADOW_PAD}" height="{height + 2 * SHADOW_PAD}" viewBox="{-SHADOW_PAD} {-SHADOW_PAD} {width + 2 * SHADOW_PAD} {height + 2 * SHADOW_PAD}" role="img" aria-label="{text["aria"]}">
<defs>
<linearGradient id="brand" x1="0" y1="0" x2="1" y2="0">
<stop offset="0%" stop-color="#6B50FF"/>
<stop offset="100%" stop-color="#C026C4"/>
</linearGradient>
<marker id="tip" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
<path d="M 0 0 L 10 5 L 0 10 z" class="muted"/>
</marker>
{theme_style(theme)}
{CARD_FILTER}
</defs>
<rect class="bg" width="{width}" height="{height}" rx="24" filter="url(#card)"/>
<g font-family="{SANS}">
<text x="40" y="44" font-size="22" font-weight="600" class="brand">{text["title"]}</text>
<text x="40" y="72" font-size="15" class="muted">{text["subtitle"]}</text>
'''
    return head + "\n".join(parts) + "\n</g>\n</svg>\n"


def main():
    ASSETS.mkdir(parents=True, exist_ok=True)
    (ASSETS / "logo.svg").write_text(logo_svg())
    for lang, suffix in (("en", ""), ("zh", ".zh-CN")):
        for theme, dark in (("light", ""), ("dark", ".dark")):
            (ASSETS / f"size-memory{suffix}{dark}.svg").write_text(size_svg(lang, theme))
            (ASSETS / f"architecture{suffix}{dark}.svg").write_text(arch_svg(lang, theme))
    print("wrote 9 svg files to", ASSETS)


if __name__ == "__main__":
    main()
