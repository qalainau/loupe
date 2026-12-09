<?php

declare(strict_types=1);

namespace Loupe\Laravel;

use Illuminate\Http\JsonResponse;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\ServiceProvider;

class LoupeServiceProvider extends ServiceProvider
{
    public function boot(): void
    {
        if (! $this->isEnabled()) {
            return;
        }

        Route::get('/_loupe/manifest.json', function (): JsonResponse {
            abort_unless($this->isEnabled(), 404);

            return response()->json((new RouteManifestBuilder())->build());
        })->name('loupe.manifest');
    }

    protected function isEnabled(): bool
    {
        $forced = config('loupe.enabled');
        if (is_bool($forced)) {
            return $forced;
        }

        return app()->environment(['local', 'testing']);
    }
}
