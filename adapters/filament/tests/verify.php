<?php

declare(strict_types=1);

// Standalone test for the --affected hashing (no Laravel or Filament needed): php adapters/filament/tests/verify.php
require __DIR__ . '/../src/Fingerprint.php';
require __DIR__ . '/../src/DependencyHasher.php';

use Loupe\Filament\DependencyHasher;
use Loupe\Filament\Fingerprint;

function check(bool $ok, string $what): void
{
    if (! $ok) {
        fwrite(STDERR, "FAIL: $what\n");
        exit(1);
    }
}

$root = sys_get_temp_dir() . '/loupe-filament-' . bin2hex(random_bytes(4));
mkdir($root . '/views/components', 0777, true);
mkdir($root . '/lang', 0777, true);

$views = ['page' => $root . '/views/page.blade.php', 'components.card' => $root . '/views/components/card.blade.php', 'inner' => $root . '/views/inner.blade.php'];
file_put_contents($views['page'], "<x-card/>@include('inner')<livewire:orders-table />");
file_put_contents($views['components.card'], '<div class="card"></div>');
file_put_contents($views['inner'], 'inner v1');

$code = <<<'PHP'
<?php
trait LoupeTestTrait {}
class LoupeTestBase { }
class LoupeTestPage extends LoupeTestBase { use LoupeTestTrait; protected string $view = 'page'; }
class LoupeTestOrdersTable { protected string $view = 'inner'; }
PHP;
file_put_contents($root . '/classes.php', $code);
require $root . '/classes.php';

$hasher = new DependencyHasher(
    fn (string $name): ?string => $views[$name] ?? null,
    fn (string $name): ?string => $name === 'orders-table' ? 'LoupeTestOrdersTable' : null,
);

$hashPage = function () use ($hasher): string {
    $fp = new Fingerprint;
    $hasher->addPageClass($fp, 'LoupeTestPage');

    return $fp->result();
};

$base = $hashPage();
check($base !== '' && strlen($base) === 16, 'resolvable page gives a 16 char hash');
check($hashPage() === $base, 'hash is stable');

file_put_contents($views['inner'], 'inner v2');
$afterInclude = $hashPage();
check($afterInclude !== $base, 'a changed @include view changes the hash');

file_put_contents($views['components.card'], '<div class="card changed"></div>');
check($hashPage() !== $afterInclude, 'a changed Blade component view changes the hash');

// Unresolvable pieces make the result '' (always treated as changed).
$fp = new Fingerprint;
(new DependencyHasher(fn () => null, fn () => null))->addPageClass($fp, 'LoupeTestPage');
check($fp->result() === '' && ! $fp->resolved(), 'a missing view is unresolved');

$fp = new Fingerprint;
$hasher->addPageClass($fp, 'DoesNotExist');
check($fp->result() === '', 'a missing class is unresolved');

$fp = new Fingerprint;
$hasher->scanBlade($fp, '@include($name)', 'dynamic');
check($fp->result() === '', 'a dynamic @include is unresolved');

$fp = new Fingerprint;
$hasher->scanBlade($fp, '<livewire:is :component="$c" />', 'dynamic');
check($fp->result() === '', 'a dynamic Livewire component is unresolved');

$fp = new Fingerprint;
$hasher->scanBlade($fp, '<livewire:unknown-thing />', 'unknown');
check($fp->result() === '', 'an unknown Livewire component is unresolved');

$fp = new Fingerprint;
$hasher->scanBlade($fp, '{{-- <livewire:unknown-thing /> --}} plain', 'commented');
check($fp->result() !== '', 'a commented-out component does not count');

// Directories (lang files, resource folders) and plain files.
file_put_contents($root . '/lang/en.json', '{"a":"1"}');
$dirHash = function () use ($root): string {
    $fp = new Fingerprint;
    $fp->directory($root . '/lang');

    return $fp->result();
};
$l1 = $dirHash();
file_put_contents($root . '/lang/en.json', '{"a":"2"}');
check($dirHash() !== $l1, 'a changed lang file changes the directory hash');

$fp = new Fingerprint;
$fp->directory($root . '/nope');
check($fp->result() === '', 'a missing directory is unresolved');

$fp = new Fingerprint;
$fp->file($root . '/missing.js');
check($fp->result() === '', 'a missing asset file is unresolved');

// A changed published asset changes the hash.
file_put_contents($root . '/plugin.js', 'a');
$assetHash = function () use ($root): string {
    $fp = new Fingerprint;
    $fp->file($root . '/plugin.js');

    return $fp->result();
};
$a1 = $assetHash();
file_put_contents($root . '/plugin.js', 'b');
check($assetHash() !== $a1, 'a changed plugin asset changes the hash');

echo "FILAMENT_ADAPTER_UNIT_OK\n";
