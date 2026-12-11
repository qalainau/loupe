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
        protected ?string $localeParam = null,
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
        $skipped = [];
        $seen = [];

        // Panels with tenancy put the tenant between the panel path and every page.
        $tenancy = $this->resolveTenancy();
        $base = $prefix . $tenancy['segment'];

        // 1. Custom Pages & Dashboard
        foreach ($this->panel->getPages() as $pageClass) {
            try {
                $routePath = method_exists($pageClass, 'getRoutePath')
                    ? (string) $pageClass::getRoutePath($this->panel)
                    : (method_exists($pageClass, 'getSlug') ? '/' . ltrim((string) $pageClass::getSlug($this->panel), '/') : '/');
                $trimmed = trim($routePath, '/');
                $isDashboard = $trimmed === '' || str_ends_with($pageClass, '\\Dashboard');
                $name = $isDashboard ? 'dashboard' : $this->slugToName($trimmed);

                $path = $this->resolvePath($base . ($trimmed === '' ? '' : '/' . $trimmed), $tenancy, [], $reason);
                if ($path === null) {
                    $this->addSkipped($skipped, $base . ($trimmed === '' ? '' : '/' . $trimmed), $reason);

                    continue;
                }
                if (isset($seen[$path])) {
                    continue;
                }
                $seen[$path] = true;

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

        // 2. Filament v5 Resources: every page the resource registers (index, create, view, edit and custom pages).
        // Pages with {record} use the first record; any other route parameter cannot be filled, so it is listed in skipped_routes.
        foreach ($this->panel->getResources() as $resourceClass) {
            try {
                $slug = (string) $resourceClass::getSlug($this->panel);
                $basePath = $base . '/' . ltrim($slug, '/');
                $pages = method_exists($resourceClass, 'getPages') ? $resourceClass::getPages() : [];
                $hash = $this->hashResourceFiles($resourceClass, $pages);
                $safe = $this->slugToName($slug);

                // A resource that does not describe its pages still gets its index, as before.
                $entries = [];
                foreach ($pages === [] ? ['index' => null] : $pages as $key => $registration) {
                    $routePath = is_object($registration) ? $this->registrationPath($registration) : null;
                    $routePath ??= self::DEFAULT_PAGE_PATHS[$key] ?? null;
                    $entries[] = [(string) $key, $registration, $routePath];
                }

                $needsRecord = false;
                foreach ($entries as [, , $routePath]) {
                    $needsRecord = $needsRecord || ($routePath !== null && str_contains($routePath, '{record}'));
                }
                $record = null;
                $recordReason = 'route parameter {record} has no sample value';
                if ($needsRecord) {
                    if (! $this->sampleFirstRecord) {
                        $recordReason .= ' (sampleFirstRecord is disabled)';
                    } elseif ($tenancy['reason'] === null) {
                        $record = $this->firstRecord($resourceClass, $tenancy['tenant']);
                        if ($record?->getRouteKey() === null) {
                            $record = null;
                            $recordReason .= ' (the resource has no record to sample)';
                        }
                    }
                }

                foreach ($entries as [$key, $registration, $routePath]) {
                    $pageName = $safe . '-' . $this->slugToName($key);
                    if ($routePath === null) {
                        $this->addSkipped($skipped, $basePath, "route path of page '$key' of resource $slug could not be read");

                        continue;
                    }
                    $trimmed = trim($routePath, '/');
                    $template = $basePath . ($trimmed === '' ? '' : '/' . $trimmed);
                    $path = $this->resolvePath(
                        $template,
                        $tenancy,
                        ['record' => $record !== null ? rawurlencode((string) $record->getRouteKey()) : null],
                        $reason,
                        ['record' => $recordReason],
                    );
                    if ($path === null) {
                        $this->addSkipped($skipped, $template, $reason);

                        continue;
                    }
                    if (isset($seen[$path])) {
                        continue;
                    }
                    $seen[$path] = true;

                    $route = [
                        'name' => $pageName,
                        'path' => $path,
                        'kind' => self::RESOURCE_KINDS[$key] ?? 'resource_page',
                        'resource' => $slug,
                    ];
                    if (($key === 'create' || $key === 'edit') && is_object($registration)) {
                        $validation = FieldValidation::inspect($registration->getPage(), $key === 'edit' ? $record : null);
                        $route = [...$route, ...$validation, 'hash' => $this->combineHash($hash, $validation)];
                    } else {
                        $route['hash'] = $hash;
                    }
                    $routes[] = $route;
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
            'skipped_routes' => $skipped,
        ];

        $locales = $this->effectiveLocales();
        if ($locales !== []) {
            $manifest['locales'] = $locales;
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
            // The variants warp's looks tool shoots, so the default run covers them (used only when loupe.yaml has no
            // `viewports:`; Loupe adds an RTL one itself when rtl_supported). desktop 1280 is where the recolor contrast
            // passes and desktop_locales run; a11y runs the motion checks under reduced motion.
            'viewports' => [
                ['name' => 'light', 'width' => 1440, 'height' => 900],
                ['name' => 'dark', 'width' => 1440, 'height' => 900, 'dark' => true],
                ['name' => 'mobile', 'width' => 390, 'height' => 844, 'mobile' => true],
                ['name' => 'desktop', 'width' => 1280, 'height' => 800],
                ['name' => 'a11y', 'width' => 1366, 'height' => 900, 'media' => ['prefers-reduced-motion' => 'reduce']],
            ],
            'locale_viewport' => 'mobile',
        ];

        // Palest primary-on-primary contrast depends on the palette: a chip with primary text on a light primary background
        // is palest with Amber, white text on primary-600 with Yellow. Loupe runs one extra pass per palette.
        $recolor = $this->recolorPalettes();
        if ($recolor !== []) {
            $looks['contrast']['recolor'] = $recolor;
        }

        // Actions mounted from the URL (?action=name, ?tableAction=name) open in a `.fi-modal-window`. Only emitted when
        // this Filament has the `mountedFromUrl` guard: without it, opening ?action=save for an action that has no modal
        // runs the action (data changes), so Loupe must not open actions from the URL at all.
        $modals = UrlActions::modalsConfig();
        if ($modals !== null) {
            $looks['modals'] = $modals;
        }

        // An explicit localeParam() wins; otherwise a language switch is the only reliable sign that ?lang= selects a locale.
        $localeParam = $this->localeParam();
        if ($localeParam !== null) {
            $looks['locale_param'] = $localeParam;
        }

        $desktopLocales = array_values(array_intersect(['de', 'fr'], $this->effectiveLocales()));
        if ($desktopLocales !== []) {
            $looks['desktop_locales'] = $desktopLocales;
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

    /** The query parameter that selects a locale, or null when there is no known way to switch it. */
    protected function localeParam(): ?string
    {
        if ($this->localeParam !== null && $this->localeParam !== '') {
            return $this->localeParam;
        }

        return $this->panel->hasPlugin('language-switch') ? 'lang' : null;
    }

    /**
     * The locales to shoot: the explicit list, or (only when a locale param is known) the app's own translations.
     *
     * @return array<int, string>
     */
    protected function effectiveLocales(): array
    {
        if ($this->locales !== [] || $this->localeParam() === null) {
            return $this->locales;
        }

        $locales = [];
        $appLocale = $this->appLocale();
        if ($appLocale !== null && $appLocale !== '') {
            $locales[] = $appLocale;
        }

        $found = [];
        $dir = $this->langPath();
        if ($dir !== null && is_dir($dir)) {
            foreach (scandir($dir) ?: [] as $entry) {
                $code = is_dir($dir . DIRECTORY_SEPARATOR . $entry) ? $entry : (str_ends_with($entry, '.json') ? substr($entry, 0, -5) : null);
                if ($code !== null && $code !== 'vendor' && preg_match('/^[a-z]{2,3}(_[A-Z]{2}|_[A-Za-z]{4})?$/', $code) === 1) {
                    $found[] = $code;
                }
            }
        }
        sort($found);

        return array_values(array_unique(array_merge($locales, $found)));
    }

    protected function appLocale(): ?string
    {
        if (! function_exists('config')) {
            return null;
        }
        $locale = config('app.locale');

        return is_string($locale) ? $locale : null;
    }

    protected function langPath(): ?string
    {
        return function_exists('lang_path') ? lang_path() : null;
    }

    /**
     * Filament's colour class whose Amber and Yellow palettes feed the recolor passes.
     */
    protected function colorClass(): string
    {
        return 'Filament\\Support\\Colors\\Color';
    }

    /**
     * Recolor palettes for looks.contrast.recolor, built from the installed Filament: each shade 50..950 of
     * Color::Amber and Color::Yellow becomes --primary-<shade>. A palette that is missing or incomplete is left out.
     *
     * @return array<int, array{name: string, vars: array<string, string>}>
     */
    protected function recolorPalettes(): array
    {
        $class = $this->colorClass();
        if (! class_exists($class)) {
            return [];
        }
        $palettes = [];
        foreach (['amber' => 'Amber', 'yellow' => 'Yellow'] as $name => $constant) {
            if (! defined("$class::$constant")) {
                continue;
            }
            $shades = constant("$class::$constant");
            if (! is_array($shades)) {
                continue;
            }
            $vars = [];
            foreach ([50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950] as $shade) {
                if (! isset($shades[$shade]) || ! is_string($shades[$shade]) || $shades[$shade] === '') {
                    continue 2;
                }
                $vars['--primary-' . $shade] = $shades[$shade];
            }
            $palettes[] = ['name' => $name, 'vars' => $vars];
        }

        return $palettes;
    }

    /**
     * @return array<string, array<int, string>>
     */
    protected function vendorTexts(): array
    {
        $locales = $this->effectiveLocales();
        if (array_intersect($locales, VendorTexts::LOCALES) === []) {
            return [];
        }
        try {
            $vendorDir = function_exists('base_path') ? base_path('vendor') : dirname((string) (new \ReflectionClass(Panel::class))->getFileName(), 4);

            return VendorTexts::collect($vendorDir, $locales);
        } catch (Throwable) {
            return [];
        }
    }

    /** Route paths of the standard resource pages, used when a registration does not expose its path. */
    protected const DEFAULT_PAGE_PATHS = [
        'index' => '/',
        'create' => '/create',
        'view' => '/{record}',
        'edit' => '/{record}/edit',
    ];

    protected const RESOURCE_KINDS = [
        'index' => 'resource_index',
        'create' => 'resource_create',
        'view' => 'resource_view',
        'edit' => 'resource_edit',
    ];

    /**
     * The route path a resource page was registered with (`ListRecords::route('/actions')` gives '/actions').
     * Filament keeps it only inside the registration's route closure, so it is read from there.
     */
    protected function registrationPath(object $registration): ?string
    {
        foreach (['getRoutePath', 'getPath'] as $getter) {
            if (method_exists($registration, $getter)) {
                $path = $registration->{$getter}();

                return is_string($path) ? $path : null;
            }
        }
        try {
            $property = new \ReflectionProperty($registration, 'route');
            $closure = $property->getValue($registration);
            if ($closure instanceof \Closure) {
                $path = (new \ReflectionFunction($closure))->getStaticVariables()['path'] ?? null;

                return is_string($path) ? $path : null;
            }
        } catch (Throwable) {
            // Falls through: the caller decides whether a default exists.
        }

        return null;
    }

    /**
     * Fill {parameters} of a route path. Optional parameters ({name?}) are dropped. Returns null and sets $reason
     * when a parameter has no value, so a path with a literal {…} is never emitted.
     *
     * @param  array<string, mixed>  $tenancy
     * @param  array<string, ?string>  $values
     * @param  array<string, string>  $reasons
     */
    protected function resolvePath(string $template, array $tenancy, array $values, ?string &$reason, array $reasons = []): ?string
    {
        $reason = null;
        if ($tenancy['reason'] !== null) {
            // The tenant segment was left as {tenant}: nothing can be requested.
            $values['tenant'] = null;
            $reasons['tenant'] = (string) $tenancy['reason'];
        }
        $template = (string) preg_replace('#/\{[^}/]+\?\}#', '', $template);
        $path = preg_replace_callback('/\{([^}]+)\}/', function (array $m) use ($values, $reasons, &$reason): string {
            $name = $m[1];
            if (isset($values[$name])) {
                return $values[$name];
            }
            $reason ??= $reasons[$name] ?? "route parameter {{$name}} has no sample value";

            return $m[0];
        }, $template);
        if ($reason !== null) {
            return null;
        }

        return $path === '' ? '/' : (string) $path;
    }

    /**
     * @param  array<int, array{path: string, reason: string}>  $skipped
     */
    protected function addSkipped(array &$skipped, string $path, ?string $reason): void
    {
        $path = $path === '' ? '/' : $path;
        foreach ($skipped as $s) {
            if ($s['path'] === $path) {
                return;
            }
        }
        $skipped[] = ['path' => $path, 'reason' => (string) $reason];
    }

    /**
     * The tenant path segment of a panel with tenancy, for the user of the manifest request.
     * segment is '' without tenancy. When a tenant is needed but cannot be chosen, reason says why and the segment
     * stays a literal /{tenant}, which resolvePath refuses (the page goes to skipped_routes).
     *
     * @return array{segment: string, tenant: ?\Illuminate\Database\Eloquent\Model, reason: ?string}
     */
    protected function resolveTenancy(): array
    {
        if (! $this->panel->hasTenancy()) {
            return ['segment' => '', 'tenant' => null, 'reason' => null];
        }
        $unresolved = fn (string $why): array => ['segment' => '/{tenant}', 'tenant' => null, 'reason' => $why];

        if (method_exists($this->panel, 'hasTenantDomain') && $this->panel->hasTenantDomain()) {
            return $unresolved('route parameter {tenant} is a domain, which has no sample value');
        }
        $user = $this->currentUser();
        if ($user === null) {
            return $unresolved('route parameter {tenant} has no sample value (the manifest request is not signed in; set headers or cookies in the config so the manifest request is signed in)');
        }
        $tenant = null;
        try {
            if (method_exists($user, 'getDefaultTenant')) {
                $tenant = $user->getDefaultTenant($this->panel);
            }
            if ($tenant === null && method_exists($user, 'getTenants')) {
                $tenants = $user->getTenants($this->panel);
                $tenants = $tenants instanceof \Illuminate\Support\Collection ? $tenants->all() : (array) $tenants;
                $tenant = $tenants === [] ? null : reset($tenants);
            }
        } catch (Throwable) {
            $tenant = null;
        }
        if ($tenant === null) {
            return $unresolved('route parameter {tenant} has no sample value (the signed-in user has no tenant)');
        }

        $attribute = $this->panel->getTenantSlugAttribute();
        $key = is_string($attribute) && $attribute !== '' ? $tenant->getAttributeValue($attribute) : $tenant->getRouteKey();
        if ($key === null || $key === '') {
            return $unresolved('route parameter {tenant} has no sample value (the tenant has no route key)');
        }
        $routePrefix = trim((string) $this->panel->getTenantRoutePrefix(), '/');

        return [
            'segment' => '/' . ($routePrefix === '' ? '' : $routePrefix . '/') . rawurlencode((string) $key),
            'tenant' => $tenant,
            'reason' => null,
        ];
    }

    /** The user the manifest request is signed in as, or null for a guest. */
    protected function currentUser(): mixed
    {
        try {
            return \Filament\Facades\Filament::auth()->user();
        } catch (Throwable) {
            return null;
        }
    }

    protected function firstRecord(string $resourceClass, ?\Illuminate\Database\Eloquent\Model $tenant = null): ?\Illuminate\Database\Eloquent\Model
    {
        try {
            $modelClass = $resourceClass::getModel();
            if ($tenant !== null && method_exists($resourceClass, 'getTenantOwnershipRelationshipName')) {
                try {
                    $scoped = $modelClass::query()->whereBelongsTo($tenant, $resourceClass::getTenantOwnershipRelationshipName())->first();
                    if ($scoped !== null) {
                        return $scoped;
                    }
                } catch (Throwable) {
                    // The model is not owned by the tenant: fall back to any record.
                }
            }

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
