<?php

declare(strict_types=1);

// Prints `looks.vendor_texts` YAML for loupe.yaml without Laravel booted (also for apps that do not use the adapter's
// manifest): php adapters/filament/bin/vendor-texts.php --vendor ./vendor --locales ja,zh_CN,zh_TW
require __DIR__ . '/../src/VendorTexts.php';

use Loupe\Filament\VendorTexts;

$opts = getopt('', ['vendor:', 'locales:']);
if (! isset($opts['vendor'])) {
    fwrite(STDERR, "usage: php vendor-texts.php --vendor <vendor dir> [--locales ja,zh_CN,zh_TW]\n");
    exit(2);
}
$locales = isset($opts['locales']) ? array_filter(explode(',', (string) $opts['locales'])) : VendorTexts::LOCALES;

echo "looks:\n  vendor_texts:\n";
foreach (VendorTexts::collect((string) $opts['vendor'], $locales) as $locale => $strings) {
    echo "    $locale:\n";
    foreach ($strings as $string) {
        echo '      - ' . json_encode($string, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n";
    }
}
