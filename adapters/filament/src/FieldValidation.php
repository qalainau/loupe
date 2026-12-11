<?php

declare(strict_types=1);

namespace Loupe\Filament;

use Filament\Actions\Action;
use Filament\Forms\Components\TextInput;
use Filament\Schemas\Components\Wizard;
use Filament\Schemas\Components\Wizard\Step;
use Filament\Forms\Components\Textarea;
use Illuminate\Support\Facades\Validator;
use Throwable;

final class FieldValidation
{
    /** Inspect the page's form without mounting it or invoking a save action. */
    public static function inspect(string $pageClass, mixed $record = null): array
    {
        try {
            $page = app($pageClass);
            if ($record !== null) {
                $page->record = $record;
                $page->data = $record->attributesToArray();
            }
            $schema = $page->getSchema('form');
            $fields = $schema->getFlatFields();
        } catch (Throwable) {
            return ['field_validation' => [['status' => 'SKIP', 'reason' => 'form schema unavailable']]];
        }

        $results = [];
        foreach ($fields as $field) {
            $path = $field->getStatePath();
            try {
                $rules = [];
                foreach ($field->getValidationRules() as $rule) {
                    if (is_string($rule) && ! str_contains($rule, 'regex:')) {
                        array_push($rules, ...explode('|', $rule));
                    } else {
                        $rules[] = $rule;
                    }
                }
                $checks = [];
                $skipped = [];
                $attributes = [];
                $numeric = in_array('numeric', $rules, true) || in_array('integer', $rules, true);
                $text = $field instanceof TextInput || $field instanceof Textarea;
                foreach ($rules as $rule) {
                    if ($rule === 'nullable') {
                        continue;
                    }
                    $cases = self::cases($rule, $numeric, $text);
                    if ($cases === []) {
                        $skipped[] = is_string($rule) ? strtok($rule, ':|') : 'custom';
                        continue;
                    }
                    $testRules = [$rule];
                    if ($numeric && preg_match('/^(min|max):/', $rule)) {
                        $testRules[] = 'numeric';
                    }
                    foreach ($cases as [$label, $value, $expected]) {
                        $actual = Validator::make(['field' => $value], ['field' => $testRules])->passes();
                        $checks[] = ['rule' => $rule, 'case' => $label, 'expected' => $expected, 'actual' => $actual];
                    }
                }
                if ($text && ! $field->isDisabled() && ! $field->isReadOnly()) {
                    // Filament renders type="text" for an input with a mask, whatever integer() or numeric() say.
                    $renderedType = $field instanceof TextInput ? (filled($field->getMask()) ? 'text' : $field->getType()) : null;
                    $attributes = array_filter([
                        'required' => $field->isRequired() ? 'true' : null,
                        'minlength' => $field->getMinLength(),
                        'maxlength' => $field->getMaxLength(),
                        'type' => in_array($renderedType, ['email', 'number'], true) ? $renderedType : null,
                        'step' => $renderedType === 'number' ? $field->getStep() : null,
                        'min' => $field instanceof TextInput ? $field->getMinValue() : null,
                        'max' => $field instanceof TextInput ? $field->getMaxValue() : null,
                    ], static fn ($v) => $v !== null);
                }
                $results[] = [
                    'field' => $path,
                    'label' => strip_tags((string) $field->getLabel()),
                    'id' => $field->getId(),
                    'control' => $field instanceof TextInput ? $field->getType() : class_basename($field),
                    'editable' => $text && ! $field->isDisabled() && ! $field->isReadOnly() && ! ($field instanceof TextInput && $field->getType() === 'password'),
                    'status' => $checks === [] ? 'SKIP' : (array_filter($checks, fn ($c) => $c['actual'] !== $c['expected']) ? 'FAIL' : 'PASS'),
                    'laravel_cases' => $checks,
                    'skipped_rules' => array_values(array_unique($skipped)),
                    'browser_attributes' => (object) array_map('strval', $attributes),
                ];
            } catch (Throwable) {
                $results[] = ['field' => $path, 'status' => 'SKIP', 'reason' => 'field depends on runtime state'];
            }
        }

        $workflows = ['wizards' => [], 'actions' => []];
        try {
            foreach ($schema->getFlatComponents() as $component) {
                if ($component instanceof Wizard) {
                    $steps = [];
                    foreach ($component->getChildSchema()->getComponents() as $step) {
                        if ($step instanceof Step) {
                            $steps[] = [
                                'label' => strip_tags((string) $step->getLabel()),
                                'id' => $step->getId(),
                                'fields' => array_values(array_map(fn ($f) => $f->getStatePath(), $step->getChildSchema()->getFlatFields())),
                            ];
                        }
                    }
                    $workflows['wizards'][] = ['id' => $component->getId(), 'start' => $component->getStartStep(), 'steps' => $steps];
                } elseif ($component instanceof Action && ! $component->isDisabled()) {
                    $workflows['actions'][] = [
                        'name' => $component->getName(),
                        'label' => strip_tags((string) $component->getLabel()),
                        'modal' => $component->shouldOpenModal(),
                        'close_button' => $component->hasModalCloseButton(),
                        'handler' => $component->getLivewireClickHandler(),
                    ];
                }
            }
        } catch (Throwable) {
            $workflows['partial'] = true;
        }

        return ['field_validation' => $results, 'form' => $workflows];
    }

    private static function cases(mixed $rule, bool $numeric, bool $text): array
    {
        return match ($rule) {
            'required' => [['empty', '', false], ['present', '1', true]],
            'email' => [['malformed', 'bad-address', false], ['valid', 'a@example.test', true]],
            'numeric' => [['text', 'abc', false], ['decimal', '1.5', true]],
            'integer' => [['decimal', '1.5', false], ['integer', '1', true]],
            'boolean' => [['text', 'abc', false], ['false', false, true]],
            default => self::boundaries($rule, $numeric, $text),
        };
    }

    private static function boundaries(mixed $rule, bool $numeric, bool $text): array
    {
        if (! is_string($rule) || ! preg_match('/^(min|max):(-?\d{1,8})$/D', $rule, $m) || (! $numeric && ! $text)) {
            return [];
        }
        $limit = (int) $m[2];
        $outside = $m[1] === 'min' ? $limit - 1 : $limit + 1;
        if ($numeric) {
            return [['boundary', $limit, true], ['outside', $outside, false]];
        }
        // Laravel skips non-implicit rules on empty strings.
        if ($limit <= 0 || $limit > 4096) {
            return [];
        }
        $cases = [['boundary', str_repeat('x', $limit), true]];
        if ($outside > 0) {
            $cases[] = ['outside', str_repeat('x', $outside), false];
        }

        return $cases;
    }
}
