<?php

declare(strict_types=1);

namespace Loupe\Filament;

use Closure;
use ReflectionClass;
use Throwable;

/**
 * Finds the files a Filament page depends on, for `loupe check --affected`.
 * Resolvers are injected so this can be tested without a booted Laravel application.
 */
class DependencyHasher
{
    /**
     * @param  Closure(string): ?string  $viewPath  view name => file, or null when it cannot be found
     * @param  Closure(string): ?string  $livewireClass  Livewire component name => class, or null
     */
    public function __construct(
        protected Closure $viewPath,
        protected Closure $livewireClass,
    ) {}

    /**
     * A page class, its parents and traits, the directory of the resource it belongs to, the view it renders
     * and the views, Blade components and Livewire components that view uses.
     */
    public function addPageClass(Fingerprint $fp, string $class): void
    {
        $this->addClass($fp, $class, true);
    }

    public function addClass(Fingerprint $fp, string $class, bool $withView = false): void
    {
        if ($fp->seen('class:' . $class)) {
            return;
        }
        try {
            $ref = new ReflectionClass($class);
        } catch (Throwable) {
            $fp->fail('class not found ' . $class);

            return;
        }
        for ($c = $ref; $c !== false; $c = $c->getParentClass()) {
            $this->addClassFile($fp, $c);
            foreach ($this->traitsOf($c) as $trait) {
                $this->addClassFile($fp, $trait);
            }
        }
        if (! $withView) {
            return;
        }
        $defaults = $ref->getDefaultProperties();
        $view = $defaults['view'] ?? null;
        if (! is_string($view) || $view === '') {
            $fp->fail('no static view for ' . $class);

            return;
        }
        $this->addView($fp, $view);
    }

    /**
     * Every PHP file in the folder that belongs to a resource (pages, schemas, tables). With the older layout
     * (Resources/UserResource.php beside Resources/UserResource/) only the sibling folder is used.
     */
    public function addResourceFolder(Fingerprint $fp, string $resourceClass): void
    {
        try {
            $file = (new ReflectionClass($resourceClass))->getFileName();
        } catch (Throwable) {
            $fp->fail('class not found ' . $resourceClass);

            return;
        }
        if (! is_string($file)) {
            $fp->fail('no file for ' . $resourceClass);

            return;
        }
        $dir = dirname($file);
        if (basename($dir) === 'Resources') {
            $sibling = $dir . DIRECTORY_SEPARATOR . pathinfo($file, PATHINFO_FILENAME);
            if (is_dir($sibling)) {
                $fp->directory($sibling, ['php']);
            }

            return;
        }
        $fp->directory($dir, ['php']);
    }

    public function addView(Fingerprint $fp, string $view): void
    {
        if ($fp->seen('view:' . $view)) {
            return;
        }
        $path = ($this->viewPath)($view);
        if (! is_string($path) || ! is_file($path)) {
            $fp->fail('view not found ' . $view);

            return;
        }
        $fp->file($path);
        $source = (string) @file_get_contents($path);
        $this->scanBlade($fp, $source, $view);
    }

    public function scanBlade(Fingerprint $fp, string $source, string $label): void
    {
        // Comments never render.
        $source = (string) preg_replace('/\{\{--.*?--\}\}/s', '', $source);

        if (preg_match_all('/@(include|includeIf|extends|component|each)\s*\(\s*(.)/', $source, $m, PREG_SET_ORDER)) {
            foreach ($m as $hit) {
                if ($hit[2] !== "'" && $hit[2] !== '"') {
                    $fp->fail('dynamic @' . $hit[1] . ' in ' . $label);
                }
            }
        }
        if (preg_match_all('/@(?:include|includeIf|extends|component|each)\s*\(\s*([\'"])([^\'"]+)\1/', $source, $m)) {
            foreach ($m[2] as $name) {
                $this->addView($fp, $name);
            }
        }
        if (preg_match_all('/@include(?:When|Unless)\s*\([^,]*,\s*([\'"])([^\'"]+)\1/', $source, $m)) {
            foreach ($m[2] as $name) {
                $this->addView($fp, $name);
            }
        }
        if (preg_match('/@includeFirst\b/', $source)) {
            $fp->fail('@includeFirst in ' . $label);
        }
        if (preg_match_all('/@livewire\s*\(\s*(.)/', $source, $m)) {
            foreach ($m[1] as $q) {
                if ($q !== "'" && $q !== '"') {
                    $fp->fail('dynamic @livewire in ' . $label);
                }
            }
        }
        if (preg_match_all('/@livewire\s*\(\s*([\'"])([^\'"]+)\1/', $source, $m)) {
            foreach ($m[2] as $name) {
                $this->addLivewire($fp, $name);
            }
        }
        if (preg_match_all('/<livewire:([\w\-.:]+)/', $source, $m)) {
            foreach ($m[1] as $name) {
                if ($name === 'is' || $name === 'dynamic-component') {
                    $fp->fail('dynamic Livewire component in ' . $label);

                    continue;
                }
                $this->addLivewire($fp, $name);
            }
        }
        if (preg_match_all('/<x-([\w\-.:]+)/', $source, $m)) {
            foreach (array_unique($m[1]) as $name) {
                if ($name === 'slot') {
                    continue;
                }
                if ($name === 'dynamic-component') {
                    $fp->fail('dynamic Blade component in ' . $label);

                    continue;
                }
                $this->addBladeComponent($fp, $name);
            }
        }
    }

    protected function addLivewire(Fingerprint $fp, string $name): void
    {
        $class = ($this->livewireClass)($name);
        if (! is_string($class)) {
            $fp->fail('Livewire component not found ' . $name);

            return;
        }
        $this->addClass($fp, $class, false);
        // A Livewire component renders its own view; hash it when it declares one by name.
        try {
            $ref = new ReflectionClass($class);
            $view = $ref->getDefaultProperties()['view'] ?? null;
            if (is_string($view) && $view !== '') {
                $this->addView($fp, $view);
            }
            if ($ref->hasMethod('render')) {
                // render() may return a view whose name only exists at runtime; look for a literal view('name').
                $file = $ref->getMethod('render')->getFileName();
                if (is_string($file)) {
                    $code = (string) @file_get_contents($file);
                    if (preg_match_all('/view\(\s*([\'"])([^\'"]+)\1/', $code, $v)) {
                        foreach ($v[2] as $viewName) {
                            $this->addView($fp, $viewName);
                        }
                    } elseif (! str_contains($file, DIRECTORY_SEPARATOR . 'livewire' . DIRECTORY_SEPARATOR . 'livewire' . DIRECTORY_SEPARATOR)) {
                        $fp->fail('cannot tell which view ' . $class . ' renders');
                    }
                }
            }
        } catch (Throwable) {
            $fp->fail('cannot inspect ' . $class);
        }
    }

    protected function addBladeComponent(Fingerprint $fp, string $name): void
    {
        $view = str_contains($name, '::')
            ? str_replace('::', '::components.', $name)
            : 'components.' . $name;
        if (($this->viewPath)($view) !== null) {
            $this->addView($fp, $view);

            return;
        }
        // Anonymous components may also be an index.blade.php inside a folder.
        if (($this->viewPath)($view . '.index') !== null) {
            $this->addView($fp, $view . '.index');

            return;
        }
        $fp->fail('Blade component not found ' . $name);
    }

    protected function addClassFile(Fingerprint $fp, ReflectionClass $c): void
    {
        $file = $c->getFileName();
        if (is_string($file)) {
            $fp->file($file);
        } elseif (! $c->isInternal()) {
            $fp->fail('no file for ' . $c->getName());
        }
    }

    /** @return array<int, ReflectionClass> */
    protected function traitsOf(ReflectionClass $c): array
    {
        $out = [];
        foreach ($c->getTraits() as $trait) {
            $out[] = $trait;
            foreach ($this->traitsOf($trait) as $nested) {
                $out[] = $nested;
            }
        }

        return $out;
    }
}
