<?php

declare(strict_types=1);

namespace Loupe\Filament;

use Filament\Panel;
use ReflectionClass;
use Throwable;

class ManifestBuilder
{
    /**
     * @param  array<int, array<string, mixed>>  $personas
     * @param  array<int, array<string, mixed>>  $extraRoutes
     * @param  array<int, string>  $locales
     */
    public function __construct(
        protected Panel $panel,
        protected array $personas = [],
        protected array $extraRoutes = [],
        protected array $locales = [],
        protected bool $rtlSupported = false,
        protected bool $sampleFirstRecord = true,
    ) {}

    /**
     * Build the Loupe v1 manifest payload for GET {prefix}/_loupe/manifest.json.
     *
     * @return array<string, mixed>
     */
    public function build(): array
    {
        $prefix = '/' . ltrim((string) $this->panel->getPath(), '/');
        $prefix = rtrim($prefix, '/');
        $routes = [];

        // 1. Custom Pages & Dashboard
        foreach ($this->panel->getPages() as $pageClass) {
            try {
                $routePath = method_exists($pageClass, 'getRoutePath')
                    ? (string) $pageClass::getRoutePath($this->panel)
                    : (method_exists($pageClass, 'getSlug') ? '/' . ltrim((string) $pageClass::getSlug($this->panel), '/') : '/');
                $trimmed = trim($routePath, '/');
                $path = $trimmed === '' ? ($prefix === '' ? '/' : $prefix) : $prefix . '/' . $trimmed;
                $isDashboard = $trimmed === '' || str_ends_with($pageClass, '\\Dashboard');
                $name = $isDashboard ? 'dashboard' : $this->slugToName($trimmed);

                $routes[] = [
                    'name' => $name,
                    'path' => $path,
                    'kind' => $isDashboard ? 'dashboard' : 'page',
                    'hash' => $this->hashClassFiles($pageClass),
                ];
            } catch (Throwable) {
                continue;
            }
        }

        // 2. Filament v5 Resources (index, create, optional first-record view/edit)
        foreach ($this->panel->getResources() as $resourceClass) {
            try {
                $slug = (string) $resourceClass::getSlug($this->panel);
                $basePath = $prefix . '/' . ltrim($slug, '/');
                $pages = method_exists($resourceClass, 'getPages') ? $resourceClass::getPages() : [];
                $hash = $this->hashResourceFiles($resourceClass, $pages);
                $safe = $this->slugToName($slug);

                $routes[] = [
                    'name' => $safe . '-index',
                    'path' => $basePath,
                    'kind' => 'resource_index',
                    'resource' => $slug,
                    'hash' => $hash,
                ];

                if (isset($pages['create'])) {
                    $validation = FieldValidation::inspect($pages['create']->getPage());
                    $routes[] = [
                        'name' => $safe . '-create',
                        'path' => $basePath . '/create',
                        'kind' => 'resource_create',
                        'resource' => $slug,
                        ...$validation,
                        'hash' => substr(hash('sha256', $hash . json_encode($validation)), 0, 16),
                    ];
                }

                if ($this->sampleFirstRecord && (isset($pages['view']) || isset($pages['edit']))) {
                    $record = $this->firstRecord($resourceClass);
                    $recordKey = $record?->getRouteKey();
                    if ($recordKey !== null) {
                        if (isset($pages['view'])) {
                            $routes[] = [
                                'name' => $safe . '-view',
                                'path' => $basePath . '/' . $recordKey,
                                'kind' => 'resource_view',
                                'resource' => $slug,
                                'hash' => $hash,
                            ];
                        }
                        if (isset($pages['edit'])) {
                            $validation = FieldValidation::inspect($pages['edit']->getPage(), $record);
                            $routes[] = [
                                'name' => $safe . '-edit',
                                'path' => $basePath . '/' . $recordKey . '/edit',
                                'kind' => 'resource_edit',
                                'resource' => $slug,
                                ...$validation,
                                'hash' => substr(hash('sha256', $hash . json_encode($validation)), 0, 16),
                            ];
                        }
                    }
                }
            } catch (Throwable) {
                continue;
            }
        }

        foreach ($this->extraRoutes as $r) {
            $routes[] = $r;
        }

        $manifest = [
            'version' => '1',
            'framework' => 'filament',
            'panel' => $this->panel->getId(),
            'prefix' => $prefix === '' ? '/' : $prefix,
            'rtl_supported' => $this->rtlSupported,
            'assets_hash' => $this->assetsHash(),
            'routes' => $routes,
        ];

        if ($this->locales !== []) {
            $manifest['locales'] = $this->locales;
        }
        $manifest['looks'] = $this->looksDefaults();
        if ($this->personas !== []) {
            $manifest['personas'] = $this->personas;
        }

        return $manifest;
    }

    /**
     * Defaults for Loupe's looks-level checks (loupe.yaml `looks:` overrides them field by field).
     *
     * @return array<string, mixed>
     */
    protected function looksDefaults(): array
    {
        $looks = [
            // Filament toggles dark mode with the `dark` class on <html>.
            'dark_class' => 'dark',
            // Filament's own muted placeholder text in empty table cells; a plugin cannot change its contrast.
            'contrast' => ['exclude' => ['.fi-ta-placeholder']],
            // Actions mounted from the URL (?action=name) open in a `.fi-modal-window`.
            'modals' => ['param' => 'action', 'scope' => '.fi-modal-window'],
        ];

        // A language switch is the only reliable sign that ?lang= selects a locale.
        if ($this->panel->hasPlugin('language-switch')) {
            $looks['locale_param'] = 'lang';
        }

        if (method_exists($this->panel, 'hasSpaMode') && $this->panel->hasSpaMode()) {
            $looks['spa'] = [
                'detect' => 'window.Livewire && Livewire.navigate',
                'navigate' => 'Livewire.navigate({url})',
            ];
        }

        return $looks;
    }

    protected function firstRecord(string $resourceClass): ?\Illuminate\Database\Eloquent\Model
    {
        try {
            $modelClass = $resourceClass::getModel();

            return $modelClass::query()->first();
        } catch (Throwable) {
            return null;
        }
    }

    /**
     * Hash the Resource PHP file plus its page classes so `loupe check --affected`
     * only re-captures resources whose PHP code actually changed.
     *
     * @param  array<string, mixed>  $pages
     */
    protected function hashResourceFiles(string $resourceClass, array $pages): string
    {
        $ctx = hash_init('sha256');
        $this->feedClassHash($ctx, $resourceClass);
        foreach ($pages as $pageReg) {
            if (is_object($pageReg) && method_exists($pageReg, 'getPage')) {
                $this->feedClassHash($ctx, (string) $pageReg->getPage());
            }
        }

        return substr(hash_final($ctx), 0, 16);
    }

    protected function hashClassFiles(string $className): string
    {
        $ctx = hash_init('sha256');
        $this->feedClassHash($ctx, $className);

        return substr(hash_final($ctx), 0, 16);
    }

    protected function feedClassHash(\HashContext $ctx, string $className): void
    {
        try {
            $ref = new ReflectionClass($className);
            $file = $ref->getFileName();
            if (is_string($file) && is_file($file)) {
                hash_update_file($ctx, $file);
            }
        } catch (Throwable) {
            hash_update($ctx, $className);
        }
    }

    protected function assetsHash(): string
    {
        $candidates = [
            public_path('build/manifest.json'),
            public_path('css/filament/filament/app.css'),
        ];
        $ctx = hash_init('sha256');
        $found = false;
        foreach ($candidates as $path) {
            if (is_file($path)) {
                hash_update_file($ctx, $path);
                $found = true;
            }
        }

        return $found ? substr(hash_final($ctx), 0, 16) : '';
    }

    protected function slugToName(string $slug): string
    {
        return trim((string) preg_replace('/[^a-zA-Z0-9_-]+/', '-', $slug), '-') ?: 'page';
    }
}
