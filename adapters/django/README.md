# Loupe Django Adapter (`loupe-django`)

Zero-config `/_loupe/manifest.json` adapter for **Django 4 / 5**.

## Install

```bash
pip install loupe-django
```

## Setup (1 line)

In `urls.py`:

```python
from django.urls import include, path

urlpatterns = [
    path("_loupe/", include("loupe_django.urls")),
    # ...your routes
]
```

Automatically returns `404` when `settings.DEBUG` is `False` (override with `LOUPE_ENABLED = True` if needed). Discovers static routes and hashes view source files for `loupe check --affected`.

```bash
loupe check --url http://127.0.0.1:8000 --all --dark --mobile
```
