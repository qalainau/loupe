from django.urls import path

from .views import manifest_view

urlpatterns = [
    path("manifest.json", manifest_view, name="loupe_manifest"),
]
