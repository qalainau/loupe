import sys
import types
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

# Lightweight Django stub so unit tests run with stdlib Python even without Django installed.
class FakeURLPattern:
    def __init__(self, pattern, callback):
        self.pattern = pattern
        self.callback = callback


class FakeURLResolver:
    def __init__(self, pattern, url_patterns):
        self.pattern = pattern
        self.url_patterns = url_patterns


class FakeHttp404(Exception):
    pass


class FakeJsonResponse(dict):
    def __init__(self, data):
        super().__init__(data=data, status=200)


def _home_view(request):
    return "home"


def _orders_view(request):
    return "orders"


class DjangoAdapterTest(unittest.TestCase):
    def setUp(self):
        self._orig_modules = {k: sys.modules.get(k) for k in ("django", "django.urls", "django.conf", "django.http")}
        django_mod = types.ModuleType("django")
        urls_mod = types.ModuleType("django.urls")
        conf_mod = types.ModuleType("django.conf")
        http_mod = types.ModuleType("django.http")

        resolver = FakeURLResolver("", [
            FakeURLPattern("", _home_view),
            FakeURLPattern("orders/", _orders_view),
            FakeURLPattern("orders/<int:pk>/", _orders_view),
            FakeURLPattern("_loupe/manifest.json", _home_view),
            FakeURLResolver("billing/", [FakeURLPattern("plans/", _orders_view)]),
        ])
        urls_mod.URLPattern = FakeURLPattern
        urls_mod.URLResolver = FakeURLResolver
        urls_mod.get_resolver = lambda: resolver

        conf_mod.settings = types.SimpleNamespace(DEBUG=True)
        http_mod.Http404 = FakeHttp404
        http_mod.JsonResponse = FakeJsonResponse

        sys.modules["django"] = django_mod
        sys.modules["django.urls"] = urls_mod
        sys.modules["django.conf"] = conf_mod
        sys.modules["django.http"] = http_mod

    def tearDown(self):
        for k, v in self._orig_modules.items():
            if v is None:
                sys.modules.pop(k, None)
            else:
                sys.modules[k] = v

    def test_build_manifest_and_prod_404(self):
        from loupe_django.views import build_manifest, manifest_view

        m = build_manifest()
        self.assertEqual(m["version"], "1")
        self.assertEqual(m["framework"], "django")
        self.assertEqual([r["path"] for r in m["routes"]], ["/", "/orders/", "/billing/plans/"])
        self.assertEqual(len(m["routes"][0]["hash"]), 16)

        resp = manifest_view(object())
        self.assertEqual(resp["status"], 200)
        self.assertEqual(len(resp["data"]["routes"]), 3)

        sys.modules["django.conf"].settings.DEBUG = False
        with self.assertRaises(FakeHttp404):
            manifest_view(object())


if __name__ == "__main__":
    unittest.main()
