import { describe, expect, it } from 'vitest'
import dialogSource from './PrimusBenchDialog.vue?raw'

describe('PrimusBench model form wiring', () => {
  it('renders the model controls inside the selected-model and input branches', () => {
    expect(dialogSource).toContain('<template v-if="modelSelected">')
    expect(dialogSource).toContain('<template v-if="needsModelInputs">')
    expect(dialogSource).toContain('supported_model_')
    expect(dialogSource).toContain('dataset_path_')
    expect(dialogSource).toContain('tokenizer_path_')
    expect(dialogSource).toContain('checkpoint_path_')
    expect(dialogSource).toContain('checkpoint_options_')
  })
})
