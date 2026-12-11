<?php

declare(strict_types=1);

namespace Loupe\Filament;

use Closure;
use Filament\Contracts\Plugin;
use Filament\Panel;
use Illuminate\Http\JsonResponse;
use Illuminate\Support\Facades\Route;

class LoupePlugin implements Plugin
{
    /** @var bool|Closure|null */
    protected bool|Closure|null $enabled = null;

    /** @var array<int, array<string, mixed>> */
    protected array $personas = [];

    /** @var array<int, array<string, mixed>> */
    protected array $extraRoutes = [];

    /** @var array<int, string> */
    protected array $locales = [];

    protected ?string $localeParam = null;

    protected bool $rtlSupported = false;

    protected bool $sampleFirstRecord = true;

    public static function make(): static
    {
        return app(static::class);
    }

    public function getId(): string
    {
        return 'loupe';
    }

    /**
     * Override when the manifest endpoint is exposed.
     * Defaults to local and testing environments only (automatically disabled in production).
     */
    public function enabled(bool|Closure $condition = true): static
    {
        $this->enabled = $condition;

        return $this;
    }

    /**
     * Register role/tenant personas for multi-role isolated sweeps.
     *
     * @param  array<int, array{name: string, headers?: array<string, string>, cookies?: array<int, array{name: string, value: string}>}>  $personas
     */
    public function personas(array $personas): static
    {
        $this->personas = $personas;

        return $this;
    }

    /**
     * Append custom routes (e.g. non-Filament pages or specific step flows).
     *
     * @param  array<int, array<string, mixed>>  $routes
     */
    public function extraRoutes(array $routes): static
    {
        $this->extraRoutes = $routes;

        return $this;
    }

    /**
     * @param  array<int, string>  $locales
     */
    public function locales(array $locales): static
    {
        $this->locales = $locales;

        return $this;
    }

    /**
     * Query parameter that selects the locale (e.g. 'lang' for ?lang=de). Without a locale() list, the locales are
     * then derived from the app's own translations.
     */
    public function localeParam(?string $param): static
    {
        $this->localeParam = $param;

        return $this;
    }

    public function rtl(bool $supported = true): static
    {
        $this->rtlSupported = $supported;

        return $this;
    }

    public function sampleFirstRecord(bool $enabled = true): static
    {
        $this->sampleFirstRecord = $enabled;

        return $this;
    }

    public function isEnabled(): bool
    {
        if ($this->enabled instanceof Closure) {
            return (bool) ($this->enabled)();
        }
        if (is_bool($this->enabled)) {
            return $this->enabled;
        }

        return app()->environment(['local', 'testing']);
    }

    public function register(Panel $panel): void
    {
        $plugin = $this;

        $panel->routes(function () use ($panel, $plugin): void {
            Route::get('/_loupe/manifest.json', function () use ($panel, $plugin): JsonResponse {
                abort_unless($plugin->isEnabled(), 404);

                $manifest = (new ManifestBuilder(
                    panel: $panel,
                    personas: $plugin->getPersonas(),
                    extraRoutes: $plugin->getExtraRoutes(),
                    locales: $plugin->getLocales(),
                    rtlSupported: $plugin->isRtlSupported(),
                    sampleFirstRecord: $plugin->shouldSampleFirstRecord(),
                    localeParam: $plugin->getLocaleParam(),
                ))->build();

                return response()->json($manifest);
            })->name('loupe.manifest');
        });
    }

    public function boot(Panel $panel): void
    {
        // No runtime boot overhead.
    }

    /** @return array<int, array<string, mixed>> */
    public function getPersonas(): array
    {
        return $this->personas;
    }

    /** @return array<int, array<string, mixed>> */
    public function getExtraRoutes(): array
    {
        return $this->extraRoutes;
    }

    /** @return array<int, string> */
    public function getLocales(): array
    {
        return $this->locales;
    }

    public function getLocaleParam(): ?string
    {
        return $this->localeParam;
    }

    public function isRtlSupported(): bool
    {
        return $this->rtlSupported;
    }

    public function shouldSampleFirstRecord(): bool
    {
        return $this->sampleFirstRecord;
    }
}
