<?php

declare(strict_types=1);

// Standalone test for the manifest routes (no Laravel or Filament needed): php adapters/filament/tests/manifest.php
// It runs ManifestBuilder against a fake panel and fake resources.

namespace {
    require __DIR__ . '/../src/Fingerprint.php';
    require __DIR__ . '/../src/DependencyHasher.php';
    require __DIR__ . '/../src/VendorTexts.php';
    require __DIR__ . '/../src/FieldValidation.php';
    require __DIR__ . '/../src/UrlActions.php';
    require __DIR__ . '/../src/ManifestBuilder.php';
}

namespace Illuminate\Database\Eloquent {
    if (! class_exists(Model::class)) {
        class Model
        {
            /** @param array<string, mixed> $attributes */
            public function __construct(public array $attributes = []) {}

            public function getRouteKey(): mixed
            {
                return $this->attributes['id'] ?? null;
            }

            public function getAttributeValue(string $key): mixed
            {
                return $this->attributes[$key] ?? null;
            }
        }
    }
}

namespace Filament {
    if (! class_exists(Panel::class)) {
        class Panel
        {
            public bool $tenancy = false;

            public ?string $tenantPrefix = null;

            public ?string $tenantSlug = null;

            /** @var array<int, string> */
            public array $plugins = [];

            /** @param array<int, class-string> $pages @param array<int, class-string> $resources */
            public function __construct(public string $path = 'admin', public array $pages = [], public array $resources = []) {}

            public function getPath(): string
            {
                return $this->path;
            }

            public function getId(): string
            {
                return 'admin';
            }

            public function getPages(): array
            {
                return $this->pages;
            }

            public function getResources(): array
            {
                return $this->resources;
            }

            public function hasTenancy(): bool
            {
                return $this->tenancy;
            }

            public function getTenantRoutePrefix(): ?string
            {
                return $this->tenantPrefix;
            }

            public function getTenantSlugAttribute(): ?string
            {
                return $this->tenantSlug;
            }

            public function hasPlugin(string $id): bool
            {
                return in_array($id, $this->plugins, true);
            }
        }
    }
}

namespace Filament\Support\Colors {
    if (! class_exists(Color::class)) {
        // The shapes of Filament's Color::Amber and Color::Yellow (every shade 50..950 as a CSS colour string).
        class Color
        {
            public const Amber = [50 => 'amber-50', 100 => 'amber-100', 200 => 'amber-200', 300 => 'amber-300', 400 => 'amber-400', 500 => 'amber-500', 600 => 'amber-600', 700 => 'amber-700', 800 => 'amber-800', 900 => 'amber-900', 950 => 'amber-950'];

            public const Yellow = [50 => 'yellow-50', 100 => 'yellow-100', 200 => 'yellow-200', 300 => 'yellow-300', 400 => 'yellow-400', 500 => 'yellow-500', 600 => 'yellow-600', 700 => 'yellow-700', 800 => 'yellow-800', 900 => 'yellow-900', 950 => 'yellow-950'];
        }
    }
}

namespace Fake {
    use Illuminate\Database\Eloquent\Model;

    class Registration
    {
        public function __construct(protected string $page, protected \Closure $route) {}

        public function getPage(): string
        {
            return $this->page;
        }

        public static function make(string $page, string $path): static
        {
            return new static($page, fn () => $path);
        }
    }

    class Dashboard
    {
        public static function getRoutePath(\Filament\Panel $panel): string
        {
            return '/';
        }
    }

    class AuditLog
    {
        public static function getRoutePath(\Filament\Panel $panel): string
        {
            return '/audit-log';
        }
    }

    class Approvals
    {
        public static function getRoutePath(\Filament\Panel $panel): string
        {
            return '/approvals/{instance}';
        }
    }

    class Page {}

    class Product extends Model {}

    class ProductResource
    {
        public static bool $noRecord = false;

        public static function getSlug(\Filament\Panel $panel): string
        {
            return 'products';
        }

        public static function getModel(): string
        {
            return Product::class;
        }

        public static function getPages(): array
        {
            return [
                'index' => Registration::make(Page::class, '/'),
                'create' => Registration::make(Page::class, '/create'),
                'view' => Registration::make(Page::class, '/{record}'),
                'edit' => Registration::make(Page::class, '/{record}/edit'),
                'actions' => Registration::make(Page::class, '/actions'),
                'calculated-fields' => Registration::make(Page::class, '/{record}/calculated-fields'),
                'compare' => Registration::make(Page::class, '/compare/{left}/{right}'),
                'duplicate' => Registration::make(Page::class, '/actions'),
            ];
        }
    }

    /** A resource whose registrations do not expose a path (default paths apply) and that has no getPages(). */
    class PlainResource
    {
        public static function getSlug(\Filament\Panel $panel): string
        {
            return 'plain';
        }
    }

    /** Real Filament keeps the path only inside the route closure of the registration. */
    class ClosureRegistration
    {
        protected \Closure $route;

        public function __construct(protected string $page, string $path)
        {
            $this->route = fn (\Filament\Panel $panel) => $path;
        }

        public function getPage(): string
        {
            return $this->page;
        }
    }

    class ClosureResource
    {
        public static function getSlug(\Filament\Panel $panel): string
        {
            return 'invoices';
        }

        public static function getPages(): array
        {
            return [
                'index' => new ClosureRegistration(Page::class, '/'),
                'calculated-fields' => new ClosureRegistration(Page::class, '/calculated-fields'),
            ];
        }
    }

    class TestBuilder extends \Loupe\Filament\ManifestBuilder
    {
        public mixed $user = null;

        public ?Model $record = null;

        public ?string $fakeAppLocale = null;

        public ?string $fakeLangPath = null;

        protected function appLocale(): ?string
        {
            return $this->fakeAppLocale;
        }

        protected function langPath(): ?string
        {
            return $this->fakeLangPath;
        }

        protected function assetsHash(): string
        {
            return 'assets';
        }

        protected function hashClassFiles(string $className): string
        {
            return 'h-' . basename(str_replace('\\', '/', $className));
        }

        protected function hashResourceFiles(string $resourceClass, array $pages): string
        {
            return 'r-' . count($pages);
        }

        protected function currentUser(): mixed
        {
            return $this->user;
        }

        protected function firstRecord(string $resourceClass, ?Model $tenant = null): ?Model
        {
            return $this->record;
        }
    }

    /** A Filament without the Color class (or its palettes): the adapter emits no recolor. */
    class NoColorBuilder extends TestBuilder
    {
        public string $colorClass = 'Missing\\Color';

        protected function colorClass(): string
        {
            return $this->colorClass;
        }
    }

    class User
    {
        /** @param array<int, Model> $tenants */
        public function __construct(public array $tenants) {}

        public function getTenants(\Filament\Panel $panel): array
        {
            return $this->tenants;
        }
    }
}

namespace {
    use Fake\TestBuilder;
    use Filament\Panel;
    use Illuminate\Database\Eloquent\Model;

    function check(bool $ok, string $what): void
    {
        if (! $ok) {
            fwrite(STDERR, "FAIL: $what\n");
            exit(1);
        }
    }

    /** @return array<string, array<string, mixed>> routes by name */
    function byName(array $manifest): array
    {
        $out = [];
        foreach ($manifest['routes'] as $r) {
            $out[$r['name']] = $r;
        }

        return $out;
    }

    /** @return array<string, string> skipped reasons by path */
    function skippedBy(array $manifest): array
    {
        $out = [];
        foreach ($manifest['skipped_routes'] as $s) {
            $out[$s['path']] = $s['reason'];
        }

        return $out;
    }

    $panel = new Panel('admin', [Fake\Dashboard::class, Fake\AuditLog::class, Fake\Approvals::class], [Fake\ProductResource::class, Fake\PlainResource::class, Fake\ClosureResource::class]);

    // 1. Custom resource pages, {record} pages, parameter pages.
    $builder = new TestBuilder($panel);
    $builder->record = new Model(['id' => 7]);
    $m = $builder->build();
    $routes = byName($m);
    $paths = array_column($m['routes'], 'path');
    check($routes['dashboard']['path'] === '/admin' && $routes['dashboard']['kind'] === 'dashboard', 'dashboard path');
    check($routes['audit-log']['path'] === '/admin/audit-log', 'panel page path');
    check($routes['products-index']['path'] === '/admin/products' && $routes['products-index']['kind'] === 'resource_index', 'index');
    check($routes['products-create']['path'] === '/admin/products/create' && $routes['products-create']['kind'] === 'resource_create', 'create');
    check($routes['products-view']['path'] === '/admin/products/7' && $routes['products-view']['kind'] === 'resource_view', 'view uses the sampled record');
    check($routes['products-edit']['path'] === '/admin/products/7/edit' && $routes['products-edit']['kind'] === 'resource_edit', 'edit uses the sampled record');
    check(isset($routes['products-edit']['field_validation']), 'edit keeps its validation result');
    check($routes['products-actions']['path'] === '/admin/products/actions' && $routes['products-actions']['kind'] === 'resource_page' && $routes['products-actions']['resource'] === 'products', 'custom resource page is listed');
    check($routes['products-actions']['hash'] === 'r-8', 'custom resource page is hashed with the resource');
    check($routes['products-calculated-fields']['path'] === '/admin/products/7/calculated-fields', 'custom page with {record} uses the sampled record');
    check(! isset($routes['products-duplicate']) && count(array_keys($paths, '/admin/products/actions', true)) === 1, 'a second page with the same path is not listed twice');
    check($routes['plain-index']['path'] === '/admin/plain', 'a resource without getPages() keeps its index');
    check($routes['invoices-calculated-fields']['path'] === '/admin/invoices/calculated-fields', 'the path is read from the registration closure');
    check(! in_array('/admin/approvals/{instance}', $paths, true) && ! preg_grep('/[{}]/', $paths), 'no emitted path contains {…}');
    $skipped = skippedBy($m);
    check(($skipped['/admin/approvals/{instance}'] ?? '') === 'route parameter {instance} has no sample value', 'panel page with a parameter is skipped with a reason');
    check(($skipped['/admin/products/compare/{left}/{right}'] ?? '') === 'route parameter {left} has no sample value', 'resource page with parameters is skipped');
    check(count($m['skipped_routes']) === 2, 'only unresolvable pages are skipped');

    // sampleFirstRecord(false) and no record: {record} pages are skipped, not requested.
    $builder = new TestBuilder($panel, sampleFirstRecord: false);
    $builder->record = new Model(['id' => 7]);
    $m = $builder->build();
    $routes = byName($m);
    $skipped = skippedBy($m);
    check(! isset($routes['products-view'], $routes['products-edit'], $routes['products-calculated-fields']), 'no {record} pages when sampling is off');
    check(str_contains($skipped['/admin/products/{record}'] ?? '', 'sampleFirstRecord is disabled'), 'sampling off is the reason');
    check(isset($routes['products-actions']), 'pages without {record} stay when sampling is off');

    $builder = new TestBuilder($panel);
    $m = $builder->build();
    check(str_contains(skippedBy($m)['/admin/products/{record}/edit'] ?? '', 'no record to sample'), 'no record is the reason');

    // 3. Tenancy resolved: the tenant key goes between the panel path and every page.
    $tenantPanel = new Panel('audit/demo', [Fake\Dashboard::class, Fake\AuditLog::class], [Fake\ProductResource::class]);
    $tenantPanel->tenancy = true;
    $team = new Model(['id' => 3, 'slug' => 'acme']);
    $builder = new TestBuilder($tenantPanel);
    $builder->user = new Fake\User([$team]);
    $builder->record = new Model(['id' => 7]);
    $m = $builder->build();
    $routes = byName($m);
    check($routes['dashboard']['path'] === '/audit/demo/3', 'tenant dashboard');
    check($routes['audit-log']['path'] === '/audit/demo/3/audit-log', 'tenant page path');
    check($routes['products-index']['path'] === '/audit/demo/3/products', 'tenant resource path');
    check($routes['products-edit']['path'] === '/audit/demo/3/products/7/edit', 'tenant record path');
    check(skippedBy($m) === ['/audit/demo/{tenant}/products/compare/{left}/{right}' => 'route parameter {left} has no sample value'] || count($m['skipped_routes']) === 1 && ! str_contains($m['skipped_routes'][0]['path'], '{tenant}'), 'only the parameter page is skipped');

    $tenantPanel->tenantSlug = 'slug';
    $tenantPanel->tenantPrefix = 'team';
    $m = (function () use ($tenantPanel, $team): array {
        $b = new TestBuilder($tenantPanel);
        $b->user = new Fake\User([$team]);

        return $b->build();
    })();
    check(byName($m)['audit-log']['path'] === '/audit/demo/team/acme/audit-log', 'tenant slug attribute and route prefix are used');

    // Tenancy unresolved: guest, or a user without tenants. No wrong paths, everything is skipped with a reason.
    $tenantPanel->tenantSlug = null;
    $tenantPanel->tenantPrefix = null;
    foreach ([['guest', null], ['no tenants', new Fake\User([])]] as [$label, $user]) {
        $b = new TestBuilder($tenantPanel);
        $b->user = $user;
        $b->record = new Model(['id' => 7]);
        $m = $b->build();
        check($m['routes'] === [], "$label: no routes are emitted");
        $skipped = skippedBy($m);
        check(str_contains($skipped['/audit/demo/{tenant}/audit-log'] ?? '', 'route parameter {tenant} has no sample value'), "$label: tenant page is skipped with a reason");
        check(isset($skipped['/audit/demo/{tenant}']) && isset($skipped['/audit/demo/{tenant}/products/{record}/edit']), "$label: dashboard and resource pages are skipped");
    }
    $b = new TestBuilder($tenantPanel);
    check(str_contains(skippedBy($b->build())['/audit/demo/{tenant}'], 'not signed in'), 'guest reason mentions sign-in');

    // looks.contrast.recolor: Amber and Yellow from the installed Filament, every shade as --primary-<shade>.
    $looks = (new TestBuilder($tenantPanel))->build()['looks'];
    $recolor = $looks['contrast']['recolor'] ?? [];
    check(array_column($recolor, 'name') === ['amber', 'yellow'], 'recolor palettes are amber and yellow');
    check(count($recolor[0]['vars']) === 11 && $recolor[0]['vars']['--primary-600'] === 'amber-600' && $recolor[1]['vars']['--primary-50'] === 'yellow-50', 'each shade becomes --primary-<shade>');
    check(($looks['contrast']['exclude'] ?? null) === ['.fi-ta-placeholder'], 'the contrast exclude list is kept next to recolor');
    $none = new Fake\NoColorBuilder($tenantPanel);
    check(! isset($none->build()['looks']['contrast']['recolor']), 'no Color class: no recolor is emitted');
    $none->colorClass = Filament\Support\Colors\Color::class;
    check(count($none->build()['looks']['contrast']['recolor']) === 2, 'the Color class is looked up through colorClass()');

    // looks.viewports: the variants warp's looks tool shoots, plus the viewport the locale pass uses.
    check(array_column($looks['viewports'], 'name') === ['light', 'dark', 'mobile', 'desktop', 'a11y'], 'default viewports are emitted');
    check($looks['viewports'][1]['dark'] === true && $looks['viewports'][2]['mobile'] === true && $looks['viewports'][2]['width'] === 390, 'dark and mobile flags are set');
    check($looks['viewports'][3]['width'] === 1280 && $looks['viewports'][4]['media'] === ['prefers-reduced-motion' => 'reduce'], 'desktop is 1280 and a11y reduces motion');
    check($looks['locale_viewport'] === 'mobile', 'locale_viewport is mobile');

    // Locales: derived from lang_path() only when a locale param is known; explicit locales win.
    $lang = sys_get_temp_dir() . '/loupe-lang-' . getmypid();
    @mkdir($lang . '/ja', 0777, true);
    @mkdir($lang . '/de', 0777, true);
    @mkdir($lang . '/vendor', 0777, true);
    @mkdir($lang . '/not_a_locale', 0777, true);
    @mkdir($lang . '/pt_BR', 0777, true);
    touch($lang . '/fr.json');
    touch($lang . '/de.json');
    touch($lang . '/readme.txt');
    $plain = new Panel('admin');
    $derive = function (Panel $panel, array $locales = [], ?string $param = null) use ($lang): TestBuilder {
        $b = new TestBuilder($panel, locales: $locales, localeParam: $param);
        $b->fakeAppLocale = 'en';
        $b->fakeLangPath = $lang;

        return $b;
    };
    $m = $derive($plain)->build();
    check(! isset($m['locales']) && ! isset($m['looks']['locale_param']) && ! isset($m['looks']['desktop_locales']), 'no locale param: no locales, no locale_param, no desktop_locales');
    $m = $derive($plain, [], 'lang')->build();
    check($m['looks']['locale_param'] === 'lang', 'localeParam() emits looks.locale_param');
    check($m['locales'] === ['en', 'de', 'fr', 'ja', 'pt_BR'], 'locales derive from the app locale first, then the sorted lang dir entries');
    check($m['looks']['desktop_locales'] === ['de', 'fr'], 'desktop_locales is de and fr intersected with the locales');
    $switchPanel = new Panel('admin');
    $switchPanel->plugins = ['language-switch'];
    $m = $derive($switchPanel)->build();
    check($m['looks']['locale_param'] === 'lang' && $m['locales'][0] === 'en' && count($m['locales']) === 5, 'a language-switch plugin keeps locale_param and enables the derived locales');
    $m = $derive($plain, ['ja', 'fr'], 'locale')->build();
    check($m['locales'] === ['ja', 'fr'] && $m['looks']['locale_param'] === 'locale', 'explicit locales win and a custom param is used');
    check($m['looks']['desktop_locales'] === ['fr'], 'desktop_locales only keeps effective locales');
    $m = $derive($plain, ['ja'], 'lang')->build();
    check(! isset($m['looks']['desktop_locales']), 'desktop_locales is omitted when the intersection is empty');
    system('rm -rf ' . escapeshellarg($lang));

    echo "FILAMENT_MANIFEST_OK\n";
}
