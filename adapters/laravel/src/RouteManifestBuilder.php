<?php

declare(strict_types=1);

namespace Loupe\Laravel;

use Illuminate\Routing\Route as LaravelRoute;
use Illuminate\Support\Facades\Route;
use ReflectionClass;
use Throwable;

class RouteManifestBuilder
{
    /** @var array<int, string> */
    protected array $skipPrefixes = [
        '_loupe',
        '_ignition',
        '_debugbar',
        'sanctum/',
        'livewire/',
        'livewire-',
        'horizon',
        'telescope',
        'pulse',
        'up',
        'api/',
    ];

    /**
     * Build the Loupe v1 manifest from registered Laravel GET routes.
     *
     * @return array<string, mixed>
     */
    public function build(): array
    {
        $routes = [];
        $seen = [];

        /** @var LaravelRoute $route */
        foreach (Route::getRoutes()->getRoutes() as $route) {
            if (! in_array('GET', $route->methods(), true)) {
                continue;
            }
            $uri = ltrim($route->uri(), '/');
            if ($this->shouldSkip($uri) || str_contains($uri, '{')) {
                continue;
            }
            $path = $uri === '' ? '/' : '/' . $uri;
            if (isset($seen[$path])) {
                continue;
            }
            $seen[$path] = true;

            $rules = FormRequestRules::forAction($route->getActionName());
            $hash = $this->hashRouteAction($route);
            $routes[] = [
                'discover_form' => true,
                ...($rules === [] ? [] : ['form_rules' => $rules]),
                'name' => $this->pathToName($path),
                'path' => $path,
                'kind' => $path === '/' ? 'dashboard' : 'page',
                'hash' => $rules === [] ? $hash : substr(hash('sha256', $hash . json_encode($rules)), 0, 16),
            ];
        }

        return [
            'version' => '1',
            'framework' => 'laravel',
            'prefix' => '/',
            'assets_hash' => $this->assetsHash(),
            'routes' => $routes,
        ];
    }

    protected function shouldSkip(string $uri): bool
    {
        foreach ($this->skipPrefixes as $prefix) {
            if ($uri === rtrim($prefix, '/') || str_starts_with($uri, $prefix)) {
                return true;
            }
        }

        return false;
    }

    protected function hashRouteAction(LaravelRoute $route): string
    {
        $ctx = hash_init('sha256');
        $action = $route->getActionName();
        hash_update($ctx, $action);

        if (str_contains($action, '@')) {
            [$class] = explode('@', $action, 2);
            $this->feedClassFile($ctx, $class);
        } elseif (class_exists($action)) {
            $this->feedClassFile($ctx, $action);
        }

        return substr(hash_final($ctx), 0, 16);
    }

    protected function feedClassFile(\HashContext $ctx, string $class): void
    {
        try {
            $file = (new ReflectionClass($class))->getFileName();
            if (is_string($file) && is_file($file)) {
                hash_update_file($ctx, $file);
            }
        } catch (Throwable) {
        }
    }

    protected function assetsHash(): string
    {
        $path = public_path('build/manifest.json');
        if (! is_file($path)) {
            return '';
        }

        return substr((string) hash_file('sha256', $path), 0, 16);
    }

    protected function pathToName(string $path): string
    {
        $trimmed = trim($path, '/');
        if ($trimmed === '') {
            return 'home';
        }

        return trim((string) preg_replace('/[^a-zA-Z0-9_-]+/', '-', $trimmed), '-') ?: 'page';
    }
}
