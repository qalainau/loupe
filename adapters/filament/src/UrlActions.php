<?php

declare(strict_types=1);

namespace Loupe\Filament;

/**
 * Tells whether the installed Filament refuses to run an action that was mounted from the URL (?action=name) and has
 * no modal. Filament then unmounts it (the `mountedFromUrl` guard in Concerns\InteractsWithActions); without the guard
 * opening ?action=save for a modal-less action EXECUTES it, so Loupe must not open actions from the URL at all.
 */
class UrlActions
{
    public const TRAIT = 'Filament\\Actions\\Concerns\\InteractsWithActions';

    private static ?bool $guarded = null;

    public static function isGuarded(): bool
    {
        return self::$guarded ??= self::detect(self::TRAIT);
    }

    /**
     * @param  string  $class  class or trait whose source file is read
     */
    public static function detect(string $class): bool
    {
        try {
            $file = (new \ReflectionClass($class))->getFileName();
            if ($file === false || ! is_file($file)) {
                return false;
            }

            return self::sourceHasGuard((string) file_get_contents($file));
        } catch (\Throwable) {
            return false;
        }
    }

    public static function sourceHasGuard(string $source): bool
    {
        return str_contains($source, 'mountedFromUrl');
    }

    /**
     * The JS expression Loupe evaluates (`{kind}` is replaced by the JS string "action" or "tableAction") that is true
     * when Livewire unmounted an action without showing a modal: nothing is mounted any more and a component remembers
     * that a default (URL) action was mounted.
     */
    public static function noneState(): string
    {
        return '(() => { const wires = (window.Livewire?.all?.() ?? []).map((component) => component.$wire).filter(Boolean);'
            . ' if (wires.some((wire) => Array.isArray(wire.mountedActions) && wire.mountedActions.length > 0)) return false;'
            . ' return wires.some((wire) => ({kind} === \'tableAction\' ? wire.hasDefaultTableActionMounted : wire.hasDefaultActionMounted) === true); })()';
    }

    /**
     * @return array<string, string>|null null when the installed Filament would run modal-less actions opened from the URL
     */
    public static function modalsConfig(): ?array
    {
        if (! self::isGuarded()) {
            return null;
        }

        return [
            'param' => 'action',
            'table_param' => 'tableAction',
            'scope' => '.fi-modal-window',
            'discover' => 'filament',
            'none_state' => self::noneState(),
        ];
    }
}
