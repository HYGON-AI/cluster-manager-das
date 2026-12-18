import { describe, expect, it } from 'vitest'
import dialogSource from './PrimusBenchDialog.vue?raw'

describe('PrimusBench model form wiring', () => {
  it('uses the guided form to submit a script and image', () => {
    expect(dialogSource).toContain('v-model.trim="form.modelScriptPath"')
    expect(dialogSource).toContain('v-model.trim="form.modelImage"')
    expect(dialogSource).toContain("source: 'script'")
    expect(dialogSource).toContain('v-model="form.nodesPerGroup"')
    expect(dialogSource).toContain('v-model="form.nodeGroupsText"')
    expect(dialogSource).toContain('modelNodeGroupPlan.value')
    expect(dialogSource).not.toContain('getPrimusBenchModels')
  })
})
