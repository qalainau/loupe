<?php

declare(strict_types=1);

// Standalone smoke test for RouteManifestBuilder helpers (no external deps required).
require __DIR__ . '/../src/RouteManifestBuilder.php';

$builder = new class extends \Loupe\Laravel\RouteManifestBuilder {
    public function testSkip(string $uri): bool { return $this->shouldSkip($uri); }
    public function testName(string $path): string { return $this->pathToName($path); }
};

assert($builder->testSkip('_loupe/manifest.json') === true, 'must skip _loupe');
assert($builder->testSkip('livewire/update') === true, 'must skip livewire');
assert($builder->testSkip('api/users') === true, 'must skip api');
assert($builder->testSkip('pricing') === false, 'must keep pricing');
assert($builder->testName('/') === 'home', 'root path name');
assert($builder->testName('/billing/plans') === 'billing-plans', 'nested path name');

echo "LARAVEL_ADAPTER_UNIT_OK\n";
