import test from 'node:test'
import assert from 'node:assert/strict'
import { contrastRatio } from 'shise-engine'
import { colorPresets, themeColors, themeCss } from '../src/theme/colors.ts'

test('all five Shise palettes meet WCAG contrast in light and dark modes', () => {
  assert.equal(colorPresets.length, 5)
  for (const preset of colorPresets) {
    const { light, dark } = themeColors(preset.sample)
    for (const tokens of [light, dark]) {
      for (const bg of [tokens['--background'], tokens['--canvas'], tokens['--accent']]) {
        assert.ok(
          contrastRatio(tokens['--primary'], bg) >= 4.5,
          `${preset.id} primary contrast on ${bg} fell below 4.5`
        )
      }
      assert.ok(
        contrastRatio(tokens['--primary-foreground'], tokens['--primary']) >= 4.5,
        `${preset.id} primary foreground contrast fell below 4.5`
      )
      for (const bg of [tokens['--background'], tokens['--canvas'], tokens['--popover']]) {
        assert.ok(
          contrastRatio(tokens['--field-focus'], bg) >= 3,
          `${preset.id} field-focus contrast on ${bg} fell below 3`
        )
      }
    }
    const css = themeCss(preset.sample)
    assert.ok(css.includes(':root{') || css.includes(':root {'))
    assert.ok(css.includes(':root[data-theme="dark"]'))
  }
})

test('invalid seed falls back cleanly to default brand palette', () => {
  const fallback = themeColors('not-a-color')
  const expected = themeColors()
  assert.deepEqual(fallback, expected)
})
