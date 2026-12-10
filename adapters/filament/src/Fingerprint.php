<?php

declare(strict_types=1);

namespace Loupe\Filament;

/**
 * Accumulates the inputs of a `loupe check --affected` hash. Anything that cannot be read or resolved marks the
 * fingerprint as unresolved, and an unresolved fingerprint yields '' so the Go side always treats the route as changed.
 */
final class Fingerprint
{
    private \HashContext $ctx;

    /** @var array<string, true> */
    private array $seen = [];

    /** @var array<int, string> */
    private array $problems = [];

    public function __construct()
    {
        $this->ctx = hash_init('sha256');
    }

    public function file(string $path): void
    {
        $real = @realpath($path);
        if ($real === false || ! is_file($real) || ! is_readable($real)) {
            $this->fail('unreadable file ' . $path);

            return;
        }
        if (isset($this->seen[$real])) {
            return;
        }
        $this->seen[$real] = true;
        $hash = @hash_file('sha256', $real);
        if ($hash === false) {
            $this->fail('unreadable file ' . $path);

            return;
        }
        hash_update($this->ctx, 'file:' . $hash . "\n");
    }

    public function seen(string $key): bool
    {
        if (isset($this->seen[$key])) {
            return true;
        }
        $this->seen[$key] = true;

        return false;
    }

    public function value(string $label, string $value): void
    {
        hash_update($this->ctx, $label . ':' . $value . "\n");
    }

    /**
     * Hash every file under a directory (sorted, so the result is stable). A missing directory is unresolved.
     *
     * @param  array<int, string>  $extensions  lower-case extensions; empty means every file
     */
    public function directory(string $dir, array $extensions = [], int $maxFiles = 3000): void
    {
        if (! is_dir($dir)) {
            $this->fail('missing directory ' . $dir);

            return;
        }
        $files = [];
        $it = new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($dir, \FilesystemIterator::SKIP_DOTS | \FilesystemIterator::FOLLOW_SYMLINKS));
        foreach ($it as $info) {
            if (! $info->isFile()) {
                continue;
            }
            if ($extensions !== [] && ! in_array(strtolower($info->getExtension()), $extensions, true)) {
                continue;
            }
            $files[] = $info->getPathname();
            if (count($files) > $maxFiles) {
                $this->fail('too many files under ' . $dir);

                return;
            }
        }
        sort($files);
        foreach ($files as $f) {
            $this->file($f);
        }
    }

    public function fail(string $why): void
    {
        $this->problems[] = $why;
    }

    public function resolved(): bool
    {
        return $this->problems === [];
    }

    /** @return array<int, string> */
    public function problems(): array
    {
        return $this->problems;
    }

    /** 16 hex characters, or '' when anything was unresolved. */
    public function result(): string
    {
        return $this->resolved() ? substr(hash_final(clone $this->ctx), 0, 16) : '';
    }
}
