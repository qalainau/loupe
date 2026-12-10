<?php

declare(strict_types=1);

namespace Loupe\Filament;

use Filament\Panel;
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
                        'hash' => $this->combineHash($hash, $validation),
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
                                'hash' => $this->combineHash($hash, $validation),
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
            // Page and section descriptions are explanatory text the cjk-space check also reads.
            'text_selectors' => 'p, h1, h2, h3, h4, h5, h6, li, .prose, .fi-section-description, .fi-header-subheading',
        ];

        // Actions mounted from the URL (?action=name, ?tableAction=name) open in a `.fi-modal-window`. Only emitted when
        // this Filament has the `mountedFromUrl` guard: without it, opening ?action=save for an action that has no modal
        // runs the action (data changes), so Loupe must not open actions from the URL at all.
        $modals = UrlActions::modalsConfig();
        if ($modals !== null) {
            $looks['modals'] = $modals;
        }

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

        // Filament's own CJK translations (and FilePond's labels) are not the plugin's; the cjk-space check skips them.
        $vendor = $this->vendorTexts();
        if ($vendor !== []) {
            $looks['vendor_texts'] = $vendor;
        }

        return $looks;
    }

    /**
     * @return array<string, array<int, string>>
     */
    protected function vendorTexts(): array
    {
        if (array_intersect($this->locales, VendorTexts::LOCALES) === []) {
            return [];
        }
        try {
            $vendorDir = function_exists('base_path') ? base_path('vendor') : dirname((string) (new \ReflectionClass(Panel::class))->getFileName(), 4);

            return VendorTexts::collect($vendorDir, $this->locales);
        } catch (Throwable) {
            return [];
        }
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
     * Hash everything a resource's pages render from, so `loupe check --affected` re-captures them when it changes:
     * the resource folder, each page class with its parents and traits, the views they render and the Livewire and
     * Blade components those views use. Returns '' (always treated as changed) when anything cannot be resolved.
     *
     * @param  array<string, mixed>  $pages
     */
    protected function hashResourceFiles(string $resourceClass, array $pages): string
    {
        $fp = new Fingerprint;
        $hasher = $this->dependencyHasher();
        $hasher->addClass($fp, $resourceClass);
        $hasher->addResourceFolder($fp, $resourceClass);
        foreach ($pages as $pageReg) {
            if (is_object($pageReg) && method_exists($pageReg, 'getPage')) {
                $hasher->addPageClass($fp, (string) $pageReg->getPage());
            }
        }

        return $fp->result();
    }

    protected function hashClassFiles(string $className): string
    {
        $fp = new Fingerprint;
        $this->dependencyHasher()->addPageClass($fp, $className);

        return $fp->result();
    }

    /**
     * @param  array<string, mixed>  $validation
     */
    protected function combineHash(string $hash, array $validation): string
    {
        // An unresolved base hash stays unresolved, so the route is always re-captured.
        return $hash === '' ? '' : substr(hash('sha256', $hash . json_encode($validation)), 0, 16);
    }

    protected function dependencyHasher(): DependencyHasher
    {
        return new DependencyHasher(
            function (string $view): ?string {
                try {
                    return view()->getFinder()->find($view);
                } catch (Throwable) {
                    return null;
                }
            },
            function (string $name): ?string {
                try {
                    if (app()->bound('livewire.factory')) {
                        return app('livewire.factory')->resolveComponentClass($name);
                    }

                    return app(\Livewire\Mechanisms\ComponentRegistry::class)->getClass($name);
                } catch (Throwable) {
                    return null;
                }
            },
        );
    }

    /**
     * Inputs that affect every page: compiled assets, every CSS and JS asset registered with Filament's asset
     * manager (the source file and its published copy under public/), translations, and composer.lock (vendor
     * package versions). Anything unresolved yields a value that changes on every run.
     */
    protected function assetsHash(): string
    {
        $fp = new Fingerprint;
        foreach ([public_path('build/manifest.json'), public_path('css/filament/filament/app.css')] as $path) {
            if (is_file($path)) {
                $fp->file($path);
            }
        }
        $fp->file(base_path('composer.lock'));
        $this->addRegisteredAssets($fp);
        $this->addTranslations($fp);

        return $fp->resolved() ? $fp->result() : 'unresolved-' . bin2hex(random_bytes(6));
    }

    protected function addRegisteredAssets(Fingerprint $fp): void
    {
        try {
            $manager = app(\Filament\Support\Assets\AssetManager::class);
            $assets = [
                ...$manager->getScripts(),
                ...$manager->getStyles(),
                ...$manager->getAlpineComponents(),
            ];
        } catch (Throwable $e) {
            $fp->fail('cannot list Filament assets: ' . $e->getMessage());

            return;
        }
        foreach ($assets as $asset) {
            try {
                $fp->value('asset', (string) $asset->getId() . '@' . (string) $asset->getPackage());
                if (method_exists($asset, 'isRemote') && $asset->isRemote()) {
                    $fp->value('remote', (string) $asset->getPath());

                    continue;
                }
                $source = method_exists($asset, 'getPath') ? $asset->getPath() : null;
                if (is_string($source) && $source !== '') {
                    $fp->file($source);
                }
                // The copy the browser actually loads (public/js/<vendor>/<package>/...).
                $fp->file($asset->getPublicPath());
            } catch (Throwable $e) {
                $fp->fail('cannot resolve Filament asset: ' . $e->getMessage());
            }
        }
    }

    protected function addTranslations(Fingerprint $fp): void
    {
        $dirs = [lang_path()];
        try {
            $loader = app('translator')->getLoader();
            if (method_exists($loader, 'namespaces')) {
                $dirs = [...$dirs, ...array_values($loader->namespaces())];
            }
        } catch (Throwable $e) {
            $fp->fail('cannot list translation folders: ' . $e->getMessage());
        }
        foreach (array_unique($dirs) as $dir) {
            if (is_dir($dir)) {
                $fp->directory($dir);
            }
        }
    }

    protected function slugToName(string $slug): string
    {
        return trim((string) preg_replace('/[^a-zA-Z0-9_-]+/', '-', $slug), '-') ?: 'page';
    }
}
