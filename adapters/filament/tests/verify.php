<?php

declare(strict_types=1);

// Standalone test for the --affected hashing (no Laravel or Filament needed): php adapters/filament/tests/verify.php
require __DIR__ . '/../src/Fingerprint.php';
require __DIR__ . '/../src/DependencyHasher.php';
require __DIR__ . '/../src/VendorTexts.php';
require __DIR__ . '/../src/UrlActions.php';

use Loupe\Filament\DependencyHasher;
use Loupe\Filament\Fingerprint;
use Loupe\Filament\UrlActions;
use Loupe\Filament\VendorTexts;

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

// Vendor texts: only strings where a CJK character touches a space, flattened from nested lang arrays.
$vendor = $root . '/vendor';
mkdir($vendor . '/filament/actions/resources/lang/ja/nested', 0777, true);
mkdir($vendor . '/filament/actions/resources/lang/zh_CN', 0777, true);
mkdir($vendor . '/filament/actions/resources/lang/de', 0777, true);
mkdir($vendor . '/filament/forms/dist/components', 0777, true);
file_put_contents($vendor . '/filament/actions/resources/lang/ja/create.php', "<?php return ['label' => ':label 作成', 'plain' => '作成', 'latin' => 'Create :label', 'nested' => ['deep' => ['x' => '<b>削除</b> :count 件']]];");
file_put_contents($vendor . '/filament/actions/resources/lang/ja/nested/more.php', "<?php return ['a' => '会議室 作成'];");
file_put_contents($vendor . '/filament/actions/resources/lang/zh_CN/create.php', "<?php return ['label' => '创建 :label'];");
file_put_contents($vendor . '/filament/actions/resources/lang/de/create.php', "<?php return ['label' => ':label erstellen'];");
file_put_contents($vendor . '/filament/forms/dist/components/file-upload.js', 'var Ar={labelIdle:\'\\u62D6\\u653E\\u6587\\u4EF6\\uFF0C\\u6216\\u8005 <span class="filepond--label-action"> \\u6D4F\\u89C8 </span>\',x:1};var Mr={labelIdle:"Drag & Drop"};export{a as default};var q={ja:Mr,zh_CN:Ar}');
$found = VendorTexts::collect($vendor, ['ja', 'zh_CN', 'de', 'zh_TW']);
check(in_array(':label 作成', $found['ja'], true) && in_array('会議室 作成', $found['ja'], true), 'ja lang files (nested folders) are read');
check(in_array('削除 :count 件', $found['ja'], true), 'nested arrays are flattened and tags stripped');
check(! in_array('作成', $found['ja'], true) && ! in_array('Create :label', $found['ja'], true), 'strings without a CJK-space pair are left out');
check(in_array('创建 :label', $found['zh_CN'], true), 'zh_CN lang file is read');
check(in_array('拖放文件，或者 浏览', $found['zh_CN'], true), 'the FilePond label of the locale is read from file-upload.js');
check(! isset($found['de']) && ! isset($found['zh_TW']), 'other locales and locales without matching strings are absent');
check(VendorTexts::collect($root . '/nope', ['ja']) === [], 'a missing vendor directory gives nothing');

// URL actions are opened only when Filament has the mountedFromUrl guard.
check(UrlActions::sourceHasGuard('if (! $this->mountedFromUrl) { $this->unmountAction(); }'), 'source with mountedFromUrl is guarded');
check(! UrlActions::sourceHasGuard('<?php trait T { public function mountAction() {} }'), 'source without mountedFromUrl is not guarded');
file_put_contents($root . '/guarded.php', '<?php class LoupeGuarded { public bool $mountedFromUrl = false; }');
file_put_contents($root . '/unguarded.php', '<?php class LoupeUnguarded { }');
require $root . '/guarded.php';
require $root . '/unguarded.php';
check(UrlActions::detect('LoupeGuarded') === true, 'a class whose file has mountedFromUrl is guarded');
check(UrlActions::detect('LoupeUnguarded') === false, 'a class whose file lacks mountedFromUrl is not guarded');
check(UrlActions::detect('LoupeNoSuchClass') === false, 'a missing class is not guarded');
check(UrlActions::modalsConfig() === null, 'without Filament installed no modals config is emitted');
check(str_contains(UrlActions::noneState(), '{kind}') && str_contains(UrlActions::noneState(), 'hasDefaultTableActionMounted'), 'none_state has the kind placeholder and the table flag');

check(str_contains(UrlActions::noneState(), '__loupeDismissed?.[{kind}]') && str_contains(UrlActions::noneState(), 'hasDefaultActionMounted'), 'none_state reads the watch flag and keeps the $wire check');
check(str_contains(UrlActions::watch(), "livewire:init") && str_contains(UrlActions::watch(), "Livewire.hook('commit'") && str_contains(UrlActions::watch(), '__loupeDismissed'), 'watch records the dismissed state from the commit hook');

echo "FILAMENT_ADAPTER_UNIT_OK\n";
