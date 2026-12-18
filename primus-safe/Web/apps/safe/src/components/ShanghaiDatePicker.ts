import { defineComponent, h, ref, type PropType } from 'vue'
import { ElDatePicker } from 'element-plus'
import { formatDisplayISO, formatDisplayTime, parseDisplayTime } from '@/utils/displayTime'

// Element Plus displays Date values in the browser zone. Adapt only its view;
// callers continue receiving real instants for API filters and comparisons.
export function toPickerDate(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(toPickerDate)
  if (value == null || value === '') return value
  const date = parseDisplayTime(value as Date)
  return date ? new Date(formatDisplayTime(date).replace(' ', 'T') + '.' +
    String(date.getUTCMilliseconds()).padStart(3, '0')) : value
}

export function fromPickerDate(value: unknown, asISO = false): unknown {
  if (Array.isArray(value)) return value.map(v => fromPickerDate(v, asISO))
  if (!(value instanceof Date)) return value
  const pad = (n: number, size = 2) => String(n).padStart(size, '0')
  const instant = new Date(`${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}T${pad(value.getHours())}:${pad(value.getMinutes())}:${pad(value.getSeconds())}.${pad(value.getMilliseconds(), 3)}+08:00`)
  return asISO ? formatDisplayISO(instant) : instant
}

export default defineComponent({
  name: 'ShanghaiDatePicker',
  inheritAttrs: false,
  props: {
    modelValue: { type: [Date, Array, String, Number] as PropType<any>, default: null },
    valueFormat: String,
  },
  emits: ['update:modelValue', 'change', 'calendar-change'],
  setup(props, { attrs, slots, emit, expose }) {
    const picker = ref<any>()
    expose({ focus: () => picker.value?.focus(), blur: () => picker.value?.blur(),
      handleOpen: () => picker.value?.handleOpen(), handleClose: () => picker.value?.handleClose() })
    return () => {
      const asISO = !!props.valueFormat?.includes('Z')
      // Calendar-only / scheduled-time strings already represent Shanghai wall time.
      const wallString = !!props.valueFormat && !asISO
      const toView = wallString ? (v: unknown) => v : toPickerDate
      const fromView = wallString ? (v: unknown) => v : (v: unknown) => fromPickerDate(v, asISO)
      const options: Record<string, any> = { ...attrs }
      const defaultValue = options.defaultValue ?? options['default-value'] ?? new Date()
      delete options['default-value']
      options.defaultValue = toPickerDate(defaultValue)
      if (!wallString && Array.isArray(options.shortcuts)) {
        options.shortcuts = options.shortcuts.map((s: any) => ({ ...s,
          value: typeof s.value === 'function' ? () => toPickerDate(s.value()) : toPickerDate(s.value),
        }))
      }
      if (options.type === 'datetime') {
        // The native 'Now' button uses the browser zone. Keep the same action
        // as a shortcut whose calendar fields are explicitly Shanghai time.
        options.showNow = false
        options.shortcuts = [{ text: 'Now (UTC+8)', value: () => toPickerDate(new Date()) }, ...(options.shortcuts || [])]
      }
      options.title = options.title || 'Asia/Shanghai (UTC+8)'
      return h(ElDatePicker, {
        ...options, ref: picker, modelValue: toView(props.modelValue) as typeof props.modelValue,
        valueFormat: wallString ? props.valueFormat : undefined,
        'onUpdate:modelValue': (v: unknown) => emit('update:modelValue', fromView(v)),
        onChange: (v: unknown) => emit('change', fromView(v)),
        onCalendarChange: (v: unknown) => emit('calendar-change', fromView(v)),
      }, slots)
    }
  },
})
