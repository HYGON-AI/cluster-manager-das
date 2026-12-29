import { describe, expect, it } from 'vitest'
import { isValidPrimusBenchName, PRIMUS_BENCH_NAME_MAX_LENGTH } from './primusBenchName'

describe('PrimusBench name validation', () => {
  it.each(['a', 'test1', 'test-all', 'test.all', `a${'1'.repeat(43)}`])('accepts %s', (value) => {
    expect(value.length).toBeLessThanOrEqual(PRIMUS_BENCH_NAME_MAX_LENGTH)
    expect(isValidPrimusBenchName(value)).toBe(true)
  })

  it.each(['', '1test', 'test_all', 'Test', 'test-', 'test.', 'a/b', `a${'1'.repeat(44)}`])(
    'rejects %s',
    (value) => expect(isValidPrimusBenchName(value)).toBe(false),
  )
})
