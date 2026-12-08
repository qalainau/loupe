<?php

declare(strict_types=1);

namespace Loupe\Filament\Testing;

use PHPUnit\Framework\Assert;
use RuntimeException;

/**
 * 1-line Loupe visual check helper for Pest / PHPUnit tests.
 *
 * Example:
 *   Loupe::check('http://127.0.0.1:8000/admin', dark: true, mobile: true, affected: true);
 */
class Loupe
{
    /**
     * @param  array<string, string>  $headers
     * @return array<string, mixed>
     */
    public static function check(
        string $url,
        bool $dark = true,
        bool $mobile = true,
        bool $all = true,
        bool $affected = false,
        bool $readOnly = false,
        ?string $email = null,
        ?string $password = null,
        ?string $outDir = null,
        ?string $baseline = null,
        float $failOnDiff = 0.0,
        array $headers = [],
    ): array {
        $bin = self::findBinary();
        $args = [
            $bin,
            'check',
            '--url', $url,
            '--dark=' . ($dark ? 'true' : 'false'),
            '--mobile=' . ($mobile ? 'true' : 'false'),
            '--all=' . ($all ? 'true' : 'false'),
        ];
        if ($affected) {
            $args[] = '--affected';
        }
        if ($readOnly) {
            $args[] = '--read-only';
        }
        if ($email !== null && $email !== '') {
            $args[] = '--email';
            $args[] = $email;
        }
        if ($password !== null && $password !== '') {
            $args[] = '--password';
            $args[] = $password;
        }
        if ($outDir !== null && $outDir !== '') {
            $args[] = '--out';
            $args[] = $outDir;
        }
        if ($baseline !== null && $baseline !== '') {
            $args[] = '--baseline';
            $args[] = $baseline;
        }
        if ($failOnDiff > 0) {
            $args[] = '--fail-on-diff';
            $args[] = (string) $failOnDiff;
        }
        foreach ($headers as $k => $v) {
            $args[] = '--header';
            $args[] = "{$k}:{$v}";
        }

        $cmd = implode(' ', array_map('escapeshellarg', $args));
        $output = [];
        $code = 0;
        exec($cmd . ' 2>&1', $output, $code);
        $raw = implode("\n", $output);
        $report = json_decode($raw, true);

        if (! is_array($report)) {
            throw new RuntimeException("Loupe check failed (exit {$code}): {$raw}");
        }

        $failCount = (int) ($report['summary']['fail'] ?? 0);
        if ($code !== 0 || $failCount > 0) {
            $details = [];
            foreach ($report['shots'] ?? [] as $shot) {
                if (($shot['status'] ?? '') !== 'PASS') {
                    $name = $shot['spec']['name'] ?? 'shot';
                    $issues = implode('; ', $shot['issues'] ?? []);
                    $details[] = "- [{$shot['status']}] {$name}: {$issues}";
                }
            }
            Assert::fail("Loupe visual check failed ({$failCount} FAIL):\n" . implode("\n", $details));
        }

        return $report;
    }

    protected static function findBinary(): string
    {
        $env = getenv('LOUPE_BIN');
        if (is_string($env) && $env !== '' && is_file($env)) {
            return $env;
        }

        return 'loupe';
    }
}
