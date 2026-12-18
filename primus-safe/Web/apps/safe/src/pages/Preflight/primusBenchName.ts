export const PRIMUS_BENCH_NAME_MAX_LENGTH = 44

export const PRIMUS_BENCH_NAME_MESSAGE =
  "请输入 1–44 个字符：仅支持小写字母、数字、'-'、'.'；必须以字母开头、以字母或数字结尾"

const PRIMUS_BENCH_NAME_PATTERN = /^[a-z](?:[a-z0-9.-]{0,42}[a-z0-9])?$/

export const isValidPrimusBenchName = (value: string) => PRIMUS_BENCH_NAME_PATTERN.test(value)
