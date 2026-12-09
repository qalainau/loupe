from __future__ import annotations

import hashlib
import inspect
import json
import re
from pathlib import Path
from typing import Any

SKIP_PREFIXES = ("_loupe", "admin/jsi18n", "static/", "media/", "__debug__")
DYNAMIC_RE = re.compile(r"[<(\*]|\\d|\(\?P")


def _path_to_name(route_path: str) -> str:
    trimmed = route_path.strip("/")
    if not trimmed:
        return "home"
    return re.sub(r"[^a-zA-Z0-9_-]+", "-", trimmed).strip("-") or "page"


def _hash_callback(callback: Any) -> str:
    h = hashlib.sha256()
    h.update(f"{getattr(callback, '__module__', '')}.{getattr(callback, '__qualname__', '')}".encode())
    try:
        src = inspect.getsourcefile(callback)
        if src and Path(src).is_file():
            h.update(Path(src).read_bytes())
    except Exception:
        pass
    return h.hexdigest()[:16]


def _walk_patterns(patterns: list[Any], prefix: str = "") -> list[dict[str, Any]]:
    from django.urls import URLPattern, URLResolver

    out: list[dict[str, Any]] = []
    for entry in patterns:
        raw = str(entry.pattern)
        raw_clean = raw.lstrip("^").rstrip("$")
        if DYNAMIC_RE.search(raw_clean):
            continue
        combined = f"{prefix.rstrip('/')}/{raw_clean.lstrip('/')}" if prefix else raw_clean
        trailing_slash = combined.endswith("/")
        combined = combined.strip("/")
        if any(combined == p.rstrip("/") or combined.startswith(p) for p in SKIP_PREFIXES):
            continue
        if isinstance(entry, URLResolver):
            out.extend(_walk_patterns(entry.url_patterns, combined + ("/" if trailing_slash else "")))
        elif isinstance(entry, URLPattern):
            route_path = "/" if not combined else f"/{combined}" + ("/" if trailing_slash else "")
            rules = _form_rules(entry.callback)
            digest = _hash_callback(entry.callback)
            if rules:
                digest = hashlib.sha256((digest + json.dumps(rules, sort_keys=True)).encode()).hexdigest()[:16]
            out.append({
                "discover_form": True,
                **({"form_rules": rules} if rules else {}),
                "name": _path_to_name(route_path),
                "path": route_path,
                "kind": "dashboard" if route_path == "/" else "page",
                "hash": digest,
            })
    return out


def build_manifest() -> dict[str, Any]:
    from django.urls import get_resolver

    seen: set[str] = set()
    routes: list[dict[str, Any]] = []
    for r in _walk_patterns(list(get_resolver().url_patterns)):
        if r["path"] in seen:
            continue
        seen.add(r["path"])
        routes.append(r)

    return {
        "version": "1",
        "framework": "django",
        "prefix": "/",
        "routes": routes,
    }


def manifest_view(request: Any) -> Any:
    from django.conf import settings
    from django.http import Http404, JsonResponse

    enabled = getattr(settings, "LOUPE_ENABLED", None)
    if enabled is None:
        enabled = bool(getattr(settings, "DEBUG", False))
    if not enabled:
        raise Http404("Not Found")

    return JsonResponse(build_manifest())


def _form_rules(callback: Any) -> dict[str, list[str]]:
    """Read class-declared fields without constructing a form or evaluating a queryset."""
    view = getattr(callback, "view_class", None)
    init = getattr(callback, "view_initkwargs", {})
    form = init.get("form_class", getattr(view, "form_class", None))
    fields = getattr(form, "base_fields", {})
    result = {}
    for name, field in fields.items():
        rules = ["required"] if field.required else []
        if getattr(field.widget, "input_type", "") == "email":
            rules.append("email")
        for prop, rule in (("min_length", "minlength"), ("max_length", "maxlength"),
                           ("min_value", "min"), ("max_value", "max"), ("step_size", "step")):
            value = getattr(field, prop, None)
            if value is not None and not callable(value):
                rules.append(f"{rule}:{value}")
        if rules:
            result[name] = rules
    return result
