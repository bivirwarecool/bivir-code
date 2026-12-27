// Self-contained Markdown renderer with a small syntax highlighter.
// Everything is escaped first; only a whitelist of inline constructs turns
// into HTML, so model output can never inject markup into the page.
"use strict";

const BivirMD = (function () {
  // -------------------------------------------------------------------------
  // Inline formatting
  // -------------------------------------------------------------------------

  function safeUrl(raw) {
    const u = String(raw || "").trim();
    if (/^(https?:\/\/|mailto:)/i.test(u)) return u;
    return "";
  }

  function unescapeMinimal(s) {
    return s.replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"');
  }

  function anchor(url, labelHtml) {
    return '<a href="' + esc(url) + '" data-external="1">' + labelHtml + "</a>";
  }

  function inline(raw) {
    const tokens = [];
    function stash(html) {
      tokens.push(html);
      return "\u0000" + (tokens.length - 1) + "\u0001";
    }
    let s = esc(String(raw == null ? "" : raw));

    // Code spans first: their contents must not be touched by anything else.
    s = s.replace(/(`+)([^`]|[^`][\s\S]*?[^`])\1(?!`)/g, function (m, ticks, inner) {
      let body = inner.replace(/\n/g, " ");
      if (body.length >= 2 && body.charAt(0) === " " && body.charAt(body.length - 1) === " " && /[^ ]/.test(body)) {
        body = body.slice(1, -1);
      }
      return stash("<code>" + body + "</code>");
    });

    // Markdown links and images.
    s = s.replace(/(!?)\[([^\]]*)\]\(\s*<?([^\s<>]+?)>?\s*\)/g, function (m, bang, text, url) {
      const clean = safeUrl(unescapeMinimal(url));
      const label = inline(text || t(bang ? "md.image" : "md.link"));
      if (!clean) return label;
      return stash(anchor(clean, bang ? label + ' <span class="img-note">' + esc(t("md.imageNote")) + '</span>' : label));
    });

    // Autolinks written as <https://...>.
    s = s.replace(/&lt;((?:https?:\/\/|mailto:)[^\s]+?)&gt;/g, function (m, url) {
      const clean = safeUrl(unescapeMinimal(url));
      if (!clean) return m;
      return stash(anchor(clean, esc(unescapeMinimal(url))));
    });

    // Bare URLs.
    s = s.replace(/(^|[\s(])((?:https?:\/\/)[^\s<]+[^\s<).,;:!?)\]])/g, function (m, pre, url) {
      const shown = unescapeMinimal(url);
      const clean = safeUrl(shown);
      if (!clean) return m;
      return pre + stash(anchor(clean, esc(shown)));
    });

    // Emphasis, strong, strikethrough.
    s = s.replace(/\*\*\*(?=\S)([\s\S]*?\S)\*\*\*/g, "<strong><em>$1</em></strong>");
    s = s.replace(/(?<![\p{L}\p{N}_])___(?=\S)([\s\S]*?\S)___(?![\p{L}\p{N}_])/gu, "<strong><em>$1</em></strong>");
    s = s.replace(/\*\*(?=\S)([\s\S]*?\S)\*\*/g, "<strong>$1</strong>");
    s = s.replace(/(?<![\p{L}\p{N}_])__(?=\S)([\s\S]*?\S)__(?![\p{L}\p{N}_])/gu, "<strong>$1</strong>");
    s = s.replace(/~~(?=\S)([\s\S]*?\S)~~/g, "<del>$1</del>");
    s = s.replace(/(?<![*\p{L}\p{N}])\*(?![\s*])([^*\n]+?)(?<![\s*])\*(?![*\p{L}\p{N}])/gu, "<em>$1</em>");
    s = s.replace(/(?<![\p{L}\p{N}_])_(?![\s_])([^_\n]+?)(?<![\s_])_(?![\p{L}\p{N}_])/gu, "<em>$1</em>");

    s = s.replace(/\n/g, "<br>");
    // Restore stashed fragments (they may nest one level via link labels).
    for (let guard = 0; guard < 5 && s.indexOf("\u0000") >= 0; guard++) {
      s = s.replace(/\u0000(\d+)\u0001/g, function (m, idx) { return tokens[Number(idx)] || ""; });
    }
    return s;
  }

  // -------------------------------------------------------------------------
  // Syntax highlighting
  // -------------------------------------------------------------------------

  const R = {
    line: /\/\/[^\n]*/.source,
    block: /\/\*[\s\S]*?\*\//.source,
    hash: /#[^\n]*/.source,
    dq: /"(?:\\.|[^"\\\n])*"/.source,
    sq: /'(?:\\.|[^'\\\n])*'/.source,
    tpl: /`(?:\\[\s\S]|[^`\\])*`/.source,
    num: /\b(?:0[xX][0-9a-fA-F_]+|0[bB][01_]+|\d[\d_]*(?:\.\d[\d_]*)?(?:[eE][+-]?\d+)?)\b/.source,
    op: /[{}()\[\].,;:+\-*/%=<>!&|^~?]+/.source,
  };

  function kw(words) {
    return "\\b(?:" + words.split(/\s+/).filter(Boolean).join("|") + ")\\b";
  }

  function ciWord(w) {
    return w.split("").map(function (ch) {
      return /[a-z]/i.test(ch) ? "[" + ch.toLowerCase() + ch.toUpperCase() + "]" : ch;
    }).join("");
  }

  function ci(words) {
    return "\\b(?:" + words.split(/\s+/).filter(Boolean).map(ciWord).join("|") + ")\\b";
  }

  const GO_KEY = "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var";
  const GO_TYPE = "bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 any rune string uint uint8 uint16 uint32 uint64 uintptr nil true false iota";
  const JS_KEY = "break case catch class const continue debugger default delete do else export extends finally for function if import in instanceof let new return super switch this throw try typeof var void while with yield async await of static get set from as type interface enum implements private public protected readonly abstract declare namespace";
  const JS_TYPE = "true false null undefined NaN Infinity string number boolean any unknown never object symbol bigint";

  const LANG_FAMILY = {
    go: "go",
    javascript: "js", typescript: "js", java: "js", c: "js", cpp: "js", csharp: "js", rust: "js",
    kotlin: "js", swift: "js", dart: "js", php: "js", scala: "js", groovy: "js", objectivec: "js",
    json: "json",
    python: "python",
    shell: "shell",
    powershell: "powershell",
    html: "html",
    css: "css",
    sql: "sql",
    yaml: "yaml",
    markdown: "markdown",
    plain: "plain",
  };

  const ALIASES = {
    golang: "go", js: "javascript", jsx: "javascript", mjs: "javascript", cjs: "javascript", node: "javascript",
    ts: "typescript", tsx: "typescript", py: "python", python3: "python", sh: "shell", bash: "shell", zsh: "shell",
    shell: "shell", console: "shell", dockerfile: "shell", ps1: "powershell", pwsh: "powershell",
    htm: "html", xml: "html", svg: "html", vue: "html", scss: "css", less: "css", jsonc: "json", json5: "json",
    cxx: "cpp", "c++": "cpp", hpp: "cpp", cs: "csharp", "c#": "csharp", rs: "rust", rb: "ruby", kt: "kotlin",
    kts: "kotlin", yml: "yaml", md: "markdown", text: "plain", txt: "plain", plaintext: "plain", plain: "plain",
    postgres: "sql", postgresql: "sql", mysql: "sql", sqlite: "sql", psql: "sql", sh_session: "shell",
  };

  function patternsFor(lang) {
    const key = ALIASES[lang] || lang || "";
    const fam = LANG_FAMILY[key] || "generic";
    switch (fam) {
      case "plain":
        return [];
      case "go":
        return [["com", R.line + "|" + R.block], ["str", R.dq + "|" + R.tpl + "|" + R.sq], ["num", R.num],
          ["key", kw(GO_KEY)], ["type", kw(GO_TYPE)], ["fn", "\\b[A-Za-z_]\\w*(?=\\s*\\()"], ["op", R.op]];
      case "js":
        return [["com", R.line + "|" + R.block], ["str", R.dq + "|" + R.sq + "|" + R.tpl], ["num", R.num],
          ["key", kw(JS_KEY)], ["type", kw(JS_TYPE)], ["fn", "\\b[A-Za-z_$][\\w$]*(?=\\s*\\()"], ["op", R.op]];
      case "json":
        return [["key", R.dq + "(?=\\s*:)"], ["str", R.dq], ["num", R.num],
          ["type", kw("true false null")], ["op", "[{}\\[\\],:]"]];
      case "python":
        return [["com", R.hash],
          ["str", /"""[\s\S]*?"""|'''[\s\S]*?'''/.source + "|" + R.dq + "|" + R.sq],
          ["key", kw("and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case")],
          ["type", kw("True False None self cls int float str bool list dict set tuple bytes object print len range enumerate zip map filter open super type isinstance Exception")],
          ["fn", "\\b[A-Za-z_]\\w*(?=\\s*\\()"], ["num", R.num], ["op", "[{}()\\[\\].,;:+\\-*/%=<>!&|^~@]+"]];
      case "shell":
        return [["com", R.hash], ["str", R.dq + "|" + R.sq],
          ["key", kw("if then else elif fi for while until do done case esac in function return exit local export readonly set unset shift source alias echo cd sudo")],
          ["var", "\\$\\{[^}]*\\}|\\$[A-Za-z_]\\w*|\\$[0-9@#?*!$-]"], ["num", R.num],
          ["op", "[|&;<>()\\[\\]{}=!+*/%:-]+"]];
      case "powershell":
        return [["com", R.hash + "|<#[\\s\\S]*?#>"], ["str", R.dq + "|" + R.sq],
          ["fn", "\\b[A-Z][a-z]+-[A-Z][A-Za-z]+\\b"],
          ["key", kw("function param begin process end if else elseif switch foreach for while do until try catch finally throw return break continue class enum filter in exit trap")],
          ["var", "\\$[A-Za-z_][\\w:]*|\\$\\{[^}]+\\}"], ["num", R.num], ["op", "[|&;<>()\\[\\]{}=!+*/%.,-]+"]];
      case "html":
        return [["com", /<!--[\s\S]*?-->/.source], ["tag", "</?[A-Za-z][\\w:-]*|/?>"],
          ["attr", "\\b[\\w:-]+(?=\\s*=)"], ["str", R.dq + "|" + R.sq], ["key", "&[a-z]+;|&#\\d+;"]];
      case "css":
        return [["com", R.block], ["str", R.dq + "|" + R.sq], ["key", "@[a-z-]+|![a-z]+"],
          ["num", "\\b(?:\\d+(?:\\.\\d+)?(?:px|em|rem|%|vh|vw|s|ms|deg|fr|pt)?)\\b"],
          ["attr", "[-a-zA-Z]+(?=\\s*:)"], ["fn", "\\b[a-zA-Z-]+(?=\\()"], ["op", "[{}()\\[\\].,;:>+~*=/]+"]];
      case "sql":
        return [["com", "--[^\\n]*|" + R.block], ["str", R.sq + "|" + R.dq],
          ["key", ci("select from where join left right inner outer full cross on group by order limit offset insert into values update set delete create table alter drop index view as and or not null is in like ilike between case when then else end distinct having union all exists primary key foreign references default constraint if replace returning with union")],
          ["type", ci("int integer bigint smallint text varchar char boolean date timestamp timestamptz numeric decimal real float serial uuid json jsonb")],
          ["fn", "\\b[A-Za-z_]\\w*(?=\\s*\\()"], ["num", R.num], ["op", "[{}()\\[\\].,;:+\\-*/%=<>!|]+"]];
      case "yaml":
        return [["com", R.hash], ["key", "(?:^|(?<=\\n))[ \\t-]*[\\w.$/-]+(?=\\s*:)"], ["str", R.dq + "|" + R.sq],
          ["type", kw("true false null yes no on off")], ["num", R.num], ["op", "[:\\-\\[\\]{},|>&*!]"]];
      case "markdown":
        return [["key", "(?:^|(?<=\\n))#{1,6}[^\\n]*"], ["type", "\\*\\*[^*\\n]+\\*\\*|__[^_\\n]+__"],
          ["str", "`[^`\\n]+`"], ["fn", "\\[[^\\]\\n]+\\]\\([^)\\n]+\\)"], ["com", "(?:^|(?<=\\n))>[^\\n]*"]];
      default:
        return [["com", R.line + "|" + R.block + "|" + R.hash], ["str", R.dq + "|" + R.sq + "|" + R.tpl], ["num", R.num],
          ["key", kw("true false null undefined if else for while return function class import export const let var def end begin select from where")],
          ["fn", "\\b[A-Za-z_]\\w*(?=\\s*\\()"], ["op", R.op]];
    }
  }

  const tokenizerCache = {};
  function tokenizer(lang) {
    if (Object.prototype.hasOwnProperty.call(tokenizerCache, lang)) return tokenizerCache[lang];
    const patterns = patternsFor(lang);
    let re = null;
    if (patterns.length) {
      try { re = new RegExp(patterns.map(function (p) { return "(" + p[1] + ")"; }).join("|"), "g"); } catch (e) { re = null; }
    }
    const entry = { re: re, classes: patterns.map(function (p) { return p[0]; }) };
    tokenizerCache[lang] = entry;
    return entry;
  }

  function highlight(code, lang) {
    const key = ALIASES[lang] || lang || "";
    const tz = tokenizer(key);
    if (!tz.re) return esc(code);
    const re = tz.re;
    re.lastIndex = 0;
    let out = "", last = 0, m;
    while ((m = re.exec(code)) !== null) {
      if (m[0].length === 0) { re.lastIndex++; continue; }
      out += esc(code.slice(last, m.index));
      let cls = "op";
      for (let i = 0; i < tz.classes.length; i++) {
        if (m[i + 1] !== undefined) { cls = tz.classes[i]; break; }
      }
      out += '<span class="tok-' + cls + '">' + esc(m[0]) + "</span>";
      last = m.index + m[0].length;
    }
    out += esc(code.slice(last));
    return out;
  }

  function codeBlock(code, lang) {
    const fallback = t("md.code");
    const label = (lang || fallback).replace(/[^a-z0-9#+._-]/gi, "") || fallback;
    return '<div class="code-block"><div class="code-head"><span class="code-lang">' + esc(label) +
      '</span><button type="button" class="code-copy" data-action="copy-code" title="' + esc(t("md.copyCode")) + '">' +
      icon("copy", 13) + "<span>" + esc(t("md.copy")) + "</span></button></div><pre><code>" + highlight(code, lang) + "</code></pre></div>";
  }

  // -------------------------------------------------------------------------
  // Block parsing
  // -------------------------------------------------------------------------

  const LIST_RE = /^(\s*)([-*+]|\d{1,9}[.)])(\s+)([\s\S]*)$/;
  const FENCE_RE = /^(\s{0,3})(`{3,}|~{3,})[ \t]*([\w#+.-]*)[ \t]*$/;
  const HEADING_RE = /^\s{0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$/;
  const HR_RE = /^\s{0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
  const QUOTE_RE = /^\s{0,3}>[ \t]?([\s\S]*)$/;

  function leadingSpaces(line) {
    const m = line.match(/^\s*/);
    return m ? m[0].length : 0;
  }

  function isTableDelimiter(line, cols) {
    if (line.indexOf("-") < 0) return false;
    const cells = splitCells(line);
    if (cells.length !== cols) return false;
    return cells.every(function (c) { return /^:?-+:?$/.test(c); });
  }

  function splitCells(line) {
    let s = line.trim();
    if (s.charAt(0) === "|") s = s.slice(1);
    if (s.charAt(s.length - 1) === "|") s = s.slice(0, -1);
    return s.split("|").map(function (c) { return c.trim(); });
  }

  function parseAligns(line) {
    return splitCells(line).map(function (c) {
      if (c.charAt(0) === ":" && c.charAt(c.length - 1) === ":") return "center";
      if (c.charAt(c.length - 1) === ":") return "right";
      if (c.charAt(0) === ":") return "left";
      return "";
    });
  }

  function renderTable(header, aligns, rows) {
    function alignAttr(i) { return aligns[i] ? ' style="text-align:' + aligns[i] + '"' : ""; }
    let html = '<div class="table-wrap"><table><thead><tr>';
    header.forEach(function (cell, i) { html += "<th" + alignAttr(i) + ">" + inline(cell) + "</th>"; });
    html += "</tr></thead><tbody>";
    rows.forEach(function (row) {
      html += "<tr>";
      for (let i = 0; i < header.length; i++) html += "<td" + alignAttr(i) + ">" + inline(row[i] || "") + "</td>";
      html += "</tr>";
    });
    html += "</tbody></table></div>";
    return html;
  }

  function isBlockStart(line) {
    return FENCE_RE.test(line) || HEADING_RE.test(line) || HR_RE.test(line) || QUOTE_RE.test(line) || LIST_RE.test(line);
  }

  function unwrapFirstParagraph(html) {
    return html.replace(/^<p>([\s\S]*?)<\/p>/, "$1");
  }

  function parseList(lines, start) {
    const first = lines[start].match(LIST_RE);
    const baseIndent = first[1].length;
    const ordered = /\d/.test(first[2]);
    const startNum = ordered ? parseInt(first[2], 10) : 1;
    const items = [];
    let current = null;
    let i = start;

    while (i < lines.length) {
      const line = lines[i];
      if (/^\s*$/.test(line)) {
        let j = i + 1;
        while (j < lines.length && /^\s*$/.test(lines[j])) j++;
        if (j >= lines.length) break;
        const next = lines[j];
        const nm = next.match(LIST_RE);
        const nIndent = leadingSpaces(next);
        const sibling = nm && nIndent === baseIndent && /\d/.test(nm[2]) === ordered;
        if (sibling || nIndent > baseIndent) {
          if (current) current.lines.push("");
          i = j;
          continue;
        }
        break;
      }
      const m = line.match(LIST_RE);
      const indent = leadingSpaces(line);
      if (m && indent === baseIndent && /\d/.test(m[2]) === ordered) {
        current = { lines: [m[4]] };
        items.push(current);
        i++;
        continue;
      }
      if (indent > baseIndent && current) {
        const strip = Math.min(indent, baseIndent + 2);
        current.lines.push(line.slice(strip));
        i++;
        continue;
      }
      if (current && !isBlockStart(line)) {
        current.lines.push(line.trim());
        i++;
        continue;
      }
      break;
    }

    const tag = ordered ? "ol" : "ul";
    const startAttr = ordered && startNum !== 1 ? ' start="' + startNum + '"' : "";
    let html = "<" + tag + startAttr + ">";
    items.forEach(function (item) {
      const body = unwrapFirstParagraph(renderBlocks(item.lines).trim());
      html += "<li>" + body + "</li>";
    });
    html += "</" + tag + ">";
    return { html: html, next: i };
  }

  function renderBlocks(lines) {
    const out = [];
    let i = 0;
    while (i < lines.length) {
      const line = lines[i];
      if (/^\s*$/.test(line)) { i++; continue; }

      let m = line.match(FENCE_RE);
      if (m) {
        const fenceChar = m[2].charAt(0);
        const lang = (m[3] || "").toLowerCase();
        const closeRe = new RegExp("^\\s{0,3}" + (fenceChar === "`" ? "`" : "~") + "{" + m[2].length + ",}\\s*$");
        const buf = [];
        i++;
        while (i < lines.length && !closeRe.test(lines[i])) { buf.push(lines[i]); i++; }
        if (i < lines.length) i++;
        out.push(codeBlock(buf.join("\n"), lang));
        continue;
      }

      m = line.match(HEADING_RE);
      if (m) {
        const lvl = m[1].length;
        out.push("<h" + lvl + ">" + inline(m[2]) + "</h" + lvl + ">");
        i++;
        continue;
      }

      if (HR_RE.test(line)) { out.push("<hr>"); i++; continue; }

      if (QUOTE_RE.test(line)) {
        const buf = [];
        while (i < lines.length && QUOTE_RE.test(lines[i])) {
          buf.push(lines[i].match(QUOTE_RE)[1]);
          i++;
        }
        out.push("<blockquote>" + renderBlocks(buf) + "</blockquote>");
        continue;
      }

      if (line.indexOf("|") >= 0 && i + 1 < lines.length && isTableDelimiter(lines[i + 1], splitCells(line).length)) {
        const header = splitCells(line);
        const aligns = parseAligns(lines[i + 1]);
        i += 2;
        const rows = [];
        while (i < lines.length && lines[i].trim() !== "" && lines[i].indexOf("|") >= 0) {
          rows.push(splitCells(lines[i]));
          i++;
        }
        out.push(renderTable(header, aligns, rows));
        continue;
      }

      m = line.match(LIST_RE);
      if (m) {
        const res = parseList(lines, i);
        out.push(res.html);
        i = res.next;
        continue;
      }

      // Paragraph.
      const buf = [line.replace(/^\s+/, "")];
      i++;
      while (i < lines.length) {
        const l = lines[i];
        if (/^\s*$/.test(l) || isBlockStart(l)) break;
        if (l.indexOf("|") >= 0 && i + 1 < lines.length && isTableDelimiter(lines[i + 1], splitCells(l).length)) break;
        buf.push(l.replace(/^\s+/, ""));
        i++;
      }
      out.push("<p>" + inline(buf.join("\n")) + "</p>");
    }
    return out.join("\n");
  }

  function render(src) {
    const text = String(src == null ? "" : src).replace(/\r\n?/g, "\n");
    return renderBlocks(text.split("\n"));
  }

  return { render: render, inline: inline, highlight: highlight };
})();
