// In-page inspection for the looks checks. Evaluated as `(<this function>)(params)` after the page has settled.
// params: { lang, locale, width, narrow, coverage, dark, darkClassMissing, scope, modal, checks, keyPatterns, allow }
// Returns [{ check, kind, sample, detail }]. `kind` is `tag.class1.class2` (the baseline key part).
(params) => {
  // ---- pure decisions (no DOM) ------------------------------------------------------------------------------------
  const decide = (() => {
    // textLeft/textRight/contentLeft/contentRight (screen px): when given, a box only counts as clipped when visible text
    // sticks out of it. textRight === null means "no visible text".
    const clipped = ({ overflowX, scrollWidth, clientWidth, text, textOverflow, fullText, textLeft, textRight, contentLeft, contentRight }) => {
      if (!['hidden', 'clip'].includes(overflowX) || !(scrollWidth > clientWidth + 1) || text.trim() === '' || textOverflow === 'ellipsis' || fullText) return false;
      if (textRight === undefined) return true;
      return textRight !== null && (textRight > contentRight + 1 || textLeft < contentLeft - 1);
    };
    const offscreen = ({ left, right, width, scrollable }) => !scrollable && (right > width + 1 || left < -1);
    const cjkSpaces = (text, lang) => {
      if (!['ja', 'zh_CN', 'zh_TW'].includes(lang)) return [];
      // Right side: Han/kana only. Left side also takes full-width punctuation. Digits and Latin letters never count.
      const left = '[\\p{Script=Han}\\p{Script=Hiragana}\\p{Script=Katakana}\\u3000-\\u303f\\uff01-\\uff0f\\uff1a-\\uff20\\uff3b-\\uff40\\uff5b-\\uff60\\uffe0-\\uffe6]';
      const right = '[\\p{Script=Han}\\p{Script=Hiragana}\\p{Script=Katakana}]';
      // Chinese date + weekday ("11月22日 周日") follows Intl formatting, so it is not reported.
      const weekday = lang.startsWith('zh') ? '(?!周[一二三四五六日天]|星期|週[一二三四五六日天])' : '';
      // Date + time ("週六 上午5:00") is the normal Intl/ICU shape too; recognised by the word that precedes the time.
      const time = '(?!上午|下午|中午|凌晨|早上|晚上|午前|午後)';
      return [...text.matchAll(new RegExp(`(${left}) +${weekday}${time}(?=${right})`, 'gu'))].map((match) => ({ index: match.index, text: text.slice(match.index, match.index + match[0].length + 1) }));
    };
    // Two convex quads (corner lists) are separated when some edge normal splits them (1px contact counts as separated).
    const separated = (p, q) => {
      for (const shape of [p, q]) {
        for (let i = 0; i < shape.length; i++) {
          const [x1, y1] = shape[i];
          const [x2, y2] = shape[(i + 1) % shape.length];
          const length = Math.hypot(x2 - x1, y2 - y1) || 1;
          const nx = (y1 - y2) / length;
          const ny = (x2 - x1) / length;
          const project = (points) => points.map(([x, y]) => x * nx + y * ny);
          const pa = project(p);
          const pb = project(q);
          if (Math.max(...pa) <= Math.min(...pb) + 1 || Math.max(...pb) <= Math.min(...pa) + 1) return true;
        }
      }
      return false;
    };
    // Overlap of canvas text boxes [{ text, left, top, right, bottom, corners? }]: wider than 10px, taller than 2px and at
    // least 25% of the smaller box. Re-drawn identical text at the same place counts once.
    const textOverlaps = (boxes) => {
      const seen = new Set();
      const list = boxes.filter((box) => {
        if (String(box.text).trim() === '' || box.right - box.left <= 0 || box.bottom - box.top <= 0) return false;
        const key = [box.text, Math.round(box.left), Math.round(box.top)].join('|');
        if (seen.has(key)) return false;
        seen.add(key);
        return true;
      }).sort((a, b) => a.left - b.left);
      const found = [];
      for (let i = 0; i < list.length; i++) {
        for (let j = i + 1; j < list.length && list[j].left < list[i].right; j++) {
          const a = list[i];
          const b = list[j];
          const width = Math.min(a.right, b.right) - Math.max(a.left, b.left);
          const height = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
          if (width <= 10 || height <= 2) continue;
          if (a.corners && b.corners && separated(a.corners, b.corners)) continue;
          const smaller = Math.min((a.right - a.left) * (a.bottom - a.top), (b.right - b.left) * (b.bottom - b.top));
          if (width * height >= smaller * 0.25) found.push({ a: a.text, b: b.text, width: Math.round(width), height: Math.round(height) });
        }
      }
      return found;
    };
    // Text hidden under another element: probe points left/middle/right; two or more not-own hits means covered.
    const covered = (points) => points.length >= 2 && points.filter((point) => !point.own).length >= 2;
    return { clipped, offscreen, cjkSpaces, textOverlaps, covered };
  })();
  const { clipped, offscreen, cjkSpaces, textOverlaps, covered } = decide;

  // ---- DOM reading ------------------------------------------------------------------------------------------------
  const scope = params.scope || 'body';
  const defaultScope = scope === 'body';
  const on = (name) => params.checks.includes(name);
  const allow = params.allow || [];
  const excluded = 'canvas, svg, input, textarea, select';
  const found = [];
  const visible = (element) => {
    const box = element.getBoundingClientRect();
    if (box.width <= 0 || box.height <= 0 || element.getClientRects().length === 0) return false;
    for (let parent = element; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent);
      if (/^rect\(0px[, ]+0px[, ]+0px[, ]+0px\)$/.test(style.clip) || /inset\(50%\)/.test(style.clipPath)) return false;
      if (style.visibility === 'hidden' || style.visibility === 'collapse' || style.display === 'none' || Number(style.opacity) === 0) return false;
    }
    return true;
  };
  // Text that is not on screen (hidden textarea/script/template content) is not counted.
  const unseenText = 'script, style, template, textarea, noscript, [hidden]';
  const textOf = (element) => {
    if (!element.querySelector(unseenText)) return (element.textContent || '').replace(/\s+/g, ' ').trim();
    let text = '';
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (!node.parentElement?.closest(unseenText)) text += `${node.nodeValue} `;
    }
    return text.replace(/\s+/g, ' ').trim();
  };
  // Text inside an inner overflow container is clipped/scrolled by that container, so it is judged by that box instead.
  const innerClip = (node, element) => {
    for (let parent = node.parentElement; parent && parent !== element; parent = parent.parentElement) {
      if (getComputedStyle(parent).overflowX !== 'visible') return true;
    }
    return false;
  };
  // Fully transparent text colour (accessibility layers above a canvas) is not visible text.
  const inkless = (element) => /rgba\([^)]*,\s*0\)$|^transparent$/.test(getComputedStyle(element).color);
  const textEdges = (element) => {
    let left = Infinity;
    let right = -Infinity;
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const parent = node.parentElement;
      if (!node.nodeValue.trim() || !parent || parent.closest(unseenText) || (parent !== element && parent.closest(excluded)) || !visible(parent) || inkless(parent) || innerClip(node, element)) continue;
      const range = document.createRange();
      range.selectNodeContents(node);
      for (const rect of range.getClientRects()) {
        if (rect.width <= 0 || rect.height <= 0) continue;
        left = Math.min(left, rect.left);
        right = Math.max(right, rect.right);
      }
    }
    return right === -Infinity ? { textLeft: null, textRight: null } : { textLeft: left, textRight: right };
  };
  const kindOf = (element) => `${element.tagName.toLowerCase()}.${[...element.classList].join('.')}`.split('.').slice(0, 3).join('.');
  const isAllowed = (check, element, text) => allow.some((entry) => {
    if (entry.check !== check) return false;
    if (entry.text !== undefined && entry.text !== '' && !(text || '').includes(entry.text)) return false;
    if (!entry.selector) return true;
    try { return element.closest(entry.selector) !== null; } catch { return false; }
  });
  const inScope = (element) => { try { return element.closest(scope) !== null; } catch { return false; } };
  // Text checks also read the page's explanatory text outside the scope (looks.text_selectors).
  const textSelectors = params.textSelectors || 'p, h1, h2, h3, h4, h5, h6, li, .prose';
  const inText = (element) => { try { return element.closest(textSelectors) !== null; } catch { return false; } };
  const add = (check, element, detail, text) => {
    if (!(inScope(element) || (check === 'cjk-space' && !params.modal && inText(element))) || isAllowed(check, element, text)) return;
    found.push({ check, kind: kindOf(element), sample: `${element.tagName.toLowerCase()}.${[...element.classList].join('.')} ${JSON.stringify(textOf(element).slice(0, 40))}`, detail });
  };
  const scrollContainer = (element) => {
    for (let parent = element.parentElement; parent; parent = parent.parentElement) {
      if (['auto', 'scroll'].includes(getComputedStyle(parent).overflowX) && parent.scrollWidth > parent.clientWidth) return true;
      // A container that is itself off screen (closed drawer/sidebar) is hidden on purpose.
      const box = parent.getBoundingClientRect();
      if (box.width > 0 && (box.right <= 0 || box.left >= innerWidth)) return true;
    }
    return false;
  };
  const opaque = (element) => {
    const style = getComputedStyle(element);
    return !['transparent', 'rgba(0, 0, 0, 0)'].includes(style.backgroundColor) || style.backgroundImage !== 'none'
      || (style.backdropFilter && style.backdropFilter !== 'none') || (style.webkitBackdropFilter && style.webkitBackdropFilter !== 'none');
  };
  let scoped;
  try { scoped = [...document.querySelectorAll(`${scope}, ${scope} *`)]; } catch { scoped = []; }

  // clipped / offscreen
  if (on('clipped') || on('offscreen')) {
    const clippedBoxes = [];
    for (const element of scoped) {
      if (element.closest(excluded) || !visible(element) || inkless(element)) continue;
      const style = getComputedStyle(element);
      const box = element.getBoundingClientRect();
      const facts = { overflowX: style.overflowX, scrollWidth: element.scrollWidth, clientWidth: element.clientWidth, text: textOf(element), textOverflow: style.textOverflow,
        fullText: element.matches('[title], [aria-label], [data-full-text]') };
      // Visible text edges are measured only for boxes that look clipped (measuring everything is slow).
      if (on('clipped') && clipped(facts)) {
        const contentLeft = box.left + element.clientLeft;
        Object.assign(facts, textEdges(element), { contentLeft, contentRight: contentLeft + element.clientWidth });
        if (clipped(facts)) clippedBoxes.push({ element, box, detail: `scrollWidth ${element.scrollWidth} > ${element.clientWidth}` });
      }
      if (on('offscreen') && params.narrow && element.matches('button, a, [role="button"]') && offscreen({ left: box.left, right: box.right, width: innerWidth, scrollable: scrollContainer(element) })) {
        add('offscreen', element, `left ${Math.round(box.left)}, right ${Math.round(box.right)} > ${innerWidth}`);
      }
    }
    // Clipped boxes nest: the box that cuts its own text is the finding, not the larger boxes around it that only grow with
    // it. A frame of the page (body or one of its first three levels, nearly as wide as the window) that spills sideways is
    // the page-level horizontal scroll check's business.
    const pageFrame = (element, box) => {
      let depth = 0;
      for (let node = element; node && node !== document.body; node = node.parentElement) depth++;
      return depth <= 3 && box.width >= innerWidth * 0.9;
    };
    for (const entry of clippedBoxes) {
      if (pageFrame(entry.element, entry.box) || clippedBoxes.some((other) => other !== entry && entry.element.contains(other.element))) continue;
      add('clipped', entry.element, entry.detail);
    }
  }

  // Only text that is really on screen counts: the box and the text reach into the viewport, nothing on the way up is invisible
  // (opacity 0, off-canvas inert or aria-hidden containers), and the point at the middle of the text reaches the text
  // (or something inside the box) rather than another element on top (a closed drawer under the page, a covered sidebar).
  const intersectsViewport = (rect) => rect.width > 0 && rect.height > 0 && rect.right > 0 && rect.bottom > 0 && rect.left < innerWidth && rect.top < innerHeight;
  const onScreen = (box, element, textNode) => {
    if (!intersectsViewport(box.getBoundingClientRect())) return false;
    for (let node = element; node; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (style.opacity === '0' || style.visibility === 'hidden') return false;
      if (node.matches('[inert], [aria-hidden="true"]') && !intersectsViewport(node.getBoundingClientRect())) return false;
    }
    const range = document.createRange();
    range.selectNodeContents(textNode);
    const rect = [...range.getClientRects()].find(intersectsViewport);
    if (!rect) return false;
    const x = Math.min(Math.max((rect.left + rect.right) / 2, 0), innerWidth - 1);
    const y = Math.min(Math.max((rect.top + rect.bottom) / 2, 0), innerHeight - 1);
    const hit = document.elementFromPoint(x, y);
    return !!hit && box.contains(hit) && (element.contains(hit) || hit.contains(element));
  };

  // transparent: floating boxes (dialogs, menus, popovers, position: fixed in scope) whose visible text has no background behind it
  if (on('transparent')) {
    const floating = new Set(document.querySelectorAll('[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [role="tooltip"], [popover]:popover-open'));
    for (const element of scoped) if (getComputedStyle(element).position === 'fixed') floating.add(element);
    // A modal shot judges the modal window itself too (it is the scope, and its backdrop may be a separate element).
    if (params.modal) { try { for (const element of document.querySelectorAll(scope)) floating.add(element); } catch {} }
    for (const box of floating) {
      if (box.closest(excluded) || !visible(box)) continue;
      const walker = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
      while (walker.nextNode()) {
        const element = walker.currentNode.parentElement;
        if (!walker.currentNode.textContent.trim() || !element || element.closest(excluded) || !visible(element) || inkless(element)) continue;
        if (!onScreen(box, element, walker.currentNode)) continue;
        let backed = false;
        for (let node = element; node; node = node.parentElement) {
          if (opaque(node)) { backed = true; break; }
          if (node === box) break;
        }
        if (!backed) {
          const rect = box.getBoundingClientRect();
          add('transparent', box, `text ${JSON.stringify(walker.currentNode.textContent.trim().slice(0, 30))} in ${Math.round(rect.width)}x${Math.round(rect.height)} box`);
          break;
        }
      }
    }
  }

  // cjk-space: half-width spaces between CJK characters (ja, zh_CN, zh_TW)
  if (on('cjk-space') && ['ja', 'zh_CN', 'zh_TW'].includes(params.lang)) {
    const explanation = textSelectors;
    const skip = `${excluded}, script, style, noscript, pre, code`;
    // Text of the framework's own translation (looks.vendor_texts): a block whose whole text has that shape is not the app's.
    const vendor = (params.vendorTexts || []).map((source) => new RegExp(source, 'u'));
    const blocks = new Map();
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      const element = node.parentElement;
      if (!element || element.closest(skip) || !(inScope(element) || inText(element)) || !visible(element) || inkless(element)) continue;
      const range = document.createRange();
      range.selectNodeContents(node);
      if (![...range.getClientRects()].some((box) => box.width > 0 && box.height > 0)) continue;
      // A sentence split over inline spans is one block. Separate paragraphs never get characters added between them.
      let block = element;
      while (block.parentElement && ['inline', 'inline-block', 'contents'].includes(getComputedStyle(block).display)) block = block.parentElement;
      const parts = blocks.get(block) || [];
      parts.push({ element, text: node.textContent });
      blocks.set(block, parts);
    }
    for (const parts of blocks.values()) {
      const text = parts.map((part) => part.text).join('');
      if (vendor.some((pattern) => pattern.test(text.replace(/\s+/g, ' ').trim()))) continue;
      for (const match of cjkSpaces(text, params.lang)) {
        let offset = 0;
        const part = parts.find((part) => { offset += part.text.length; return offset > match.index; });
        add('cjk-space', part.element, `${JSON.stringify(match.text)} at ${match.index}`);
      }
    }
  }

  // covered: text under another element (desktop viewport only)
  if (on('covered') && params.coverage) {
    const seen = new Set();
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      const element = node.parentElement;
      if (!node.textContent.trim() || !element || seen.has(element) || !inScope(element) || element.closest(excluded) || element.closest(unseenText)) continue;
      if (!visible(element) || inkless(element) || getComputedStyle(element).pointerEvents === 'none') continue;
      // Content of a closed <details> (other than its summary) is not on screen.
      const closed = element.closest('details:not([open])');
      if (closed && !element.closest('summary')) continue;
      const range = document.createRange();
      range.selectNodeContents(node);
      const rect = [...range.getClientRects()].find((box) => box.width > 0 && box.height > 0);
      if (!rect) continue;
      let left = Math.max(rect.left, 0);
      let right = Math.min(rect.right, innerWidth);
      let top = Math.max(rect.top, 0);
      let bottom = Math.min(rect.bottom, innerHeight);
      // Anything cut off by an overflow container is not "hidden below", it is scrolled away.
      for (let parent = element.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
        const style = getComputedStyle(parent);
        if (style.overflowX === 'visible' && style.overflowY === 'visible') continue;
        const box = parent.getBoundingClientRect();
        left = Math.max(left, box.left); right = Math.min(right, box.right); top = Math.max(top, box.top); bottom = Math.min(bottom, box.bottom);
      }
      if (right - left < 6 || bottom - top < 4) continue;
      seen.add(element);
      const y = (top + bottom) / 2;
      // Flowing under sticky/fixed elements is deliberate, unless that element also contains the text.
      const pinned = (hit) => {
        for (let node = hit; node && node !== document.body; node = node.parentElement) {
          if (['sticky', 'fixed'].includes(getComputedStyle(node).position)) return !node.contains(element);
        }
        return false;
      };
      // A top element that paints nothing (a transparent button box touching the text edge) does not hide it.
      const painted = (hit) => {
        for (let node = hit; node && !node.contains(element); node = node.parentElement) {
          if (node.closest('svg, img, canvas, video') || opaque(node)) return true;
          if ([...node.childNodes].some((child) => child.nodeType === 3 && child.textContent.trim() !== '')) return true;
        }
        return false;
      };
      const points = [left + 2, (left + right) / 2, right - 2].map((x) => {
        const hit = document.elementFromPoint(x, y);
        return { own: !hit || hit === element || element.contains(hit) || hit.contains(element) || pinned(hit) || !painted(hit), hit };
      });
      if (covered(points)) {
        const hit = points.find((point) => !point.own).hit;
        add('covered', element, `by ${hit.tagName.toLowerCase()}.${[...hit.classList].slice(0, 3).join('.')}, text ${JSON.stringify(node.textContent.trim().slice(0, 30))}`);
      }
    }
  }

  // text-overlap: canvas text recorded by the canvas hook
  if (on('text-overlap')) {
    for (const canvas of document.querySelectorAll('canvas')) {
      if (!visible(canvas) || !inScope(canvas)) continue;
      const pairs = textOverlaps(window.__loupeCanvasText?.(canvas) ?? []);
      if (pairs.length) {
        let owner = canvas;
        if (!defaultScope) { try { owner = canvas.closest(scope) || canvas; } catch {} }
        add('text-overlap', owner, `${pairs.length} overlap(s), first ${JSON.stringify(pairs[0].a)} / ${JSON.stringify(pairs[0].b)} (${pairs[0].width}x${pairs[0].height})`);
      }
    }
  }

  // light-box: large opaque light boxes left in a dark variant (+ the dark class check when a class is configured)
  if (on('light-box') && params.dark) {
    if (params.darkClassMissing) {
      const html = document.documentElement;
      if (!isAllowed('light-box', html)) found.push({ check: 'light-box', kind: 'html.', sample: 'html', detail: `the page is not in dark mode (<html> has no "${params.darkClass}" class)` });
    }
    const candidates = defaultScope ? [...document.querySelectorAll('body *')] : [...document.querySelectorAll(scope)];
    const seen = new Set();
    for (const element of candidates) {
      if (isAllowed('light-box', element)) continue;
      // An image, frame or canvas is content, not a background.
      if (element.matches('img, video, iframe, canvas, svg, picture, object, embed')) continue;
      const box = element.getBoundingClientRect();
      if (box.width < 80 || box.height < 24 || box.bottom < 0 || box.top > innerHeight * 3) continue;
      const match = getComputedStyle(element).backgroundColor.match(/rgba?\(([\d.]+), ([\d.]+), ([\d.]+)(?:, ([\d.]+))?\)/);
      if (!match || Number(match[4] ?? 1) < 0.9) continue;
      const [red, green, blue] = [match[1], match[2], match[3]].map(Number);
      if ((0.2126 * red + 0.7152 * green + 0.0722 * blue) / 255 > 0.88) {
        const kind = kindOf(element);
        const sample = `${kind} (${Math.round(box.width)}x${Math.round(box.height)})`;
        if (seen.has(sample)) continue;
        seen.add(sample);
        if (seen.size <= 5) found.push({ check: 'light-box', kind, sample, detail: 'light background left in dark mode' });
      }
    }
  }

  // lang: locale variants only
  if (params.locale) {
    const normalLang = (value) => String(value ?? '').toLowerCase().replace(/_/g, '-');
    if (on('lang')) {
      const htmlLang = document.documentElement.lang;
      if (normalLang(htmlLang) !== normalLang(params.lang) && !isAllowed('lang', document.documentElement)) {
        found.push({ check: 'lang', kind: 'html.', sample: `html ${JSON.stringify(htmlLang)}`, detail: `<html lang> is "${htmlLang}", not ${params.lang}` });
      }
    }
  }
  // keys: every run, the default language and locale variants alike
  {
    if (on('keys')) {
      const skipSelector = 'code, kbd, samp, pre, script, style, noscript, textarea, [class*="source-code"]';
      const looksLikeFile = /\.(php|js|cjs|mjs|css|json|html|csv|tsv|xlsx?|docx?|pptx?|zip|png|jpe?g|gif|svg|webp|md|txt|pdf|xml|ya?ml|blade|vue|ts)$/i;
      const patterns = [];
      for (const source of params.keyPatterns || []) {
        try { patterns.push({ regex: new RegExp(source, 'u'), leaf: source.startsWith('^') && source.endsWith('$') }); } catch {}
      }
      const seenText = new Set();
      for (const element of document.body.querySelectorAll('*')) {
        if (element.closest(skipSelector) || element.getClientRects().length === 0) continue;
        const own = [...element.childNodes].filter((node) => node.nodeType === 3).map((node) => node.textContent).join(' ').replace(/\s+/g, ' ').trim();
        if (own === '' || seenText.has(own)) continue;
        const hit = patterns.some(({ regex, leaf }) => (leaf
          // An anchored pattern describes a whole-text key such as `module.section.label`: only leaf elements, and not file names, URLs, e-mails, domains or versions.
          ? element.children.length === 0 && regex.test(own) && !looksLikeFile.test(own) && !/^https?:|@|\//.test(own) && !/\.(com|net|org|io|dev|app|jp|co|ai|me|test|local)$/i.test(own) && !/^v?\d+(\.\d+)+$/.test(own)
          : regex.test(own)));
        if (!hit) continue;
        seenText.add(own);
        if (isAllowed('keys', element, own)) continue;
        found.push({ check: 'keys', kind: kindOf(element), sample: JSON.stringify(own.slice(0, 80)), detail: 'untranslated key on screen' });
      }
    }
  }
  return found;
}
