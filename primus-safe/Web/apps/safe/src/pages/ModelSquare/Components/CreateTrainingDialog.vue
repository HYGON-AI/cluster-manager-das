<template>
  <el-dialog
    v-model="dialogVisible"
    :title="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_b6fe7f5e')"
    :close-on-click-modal="false"
    width="860"
    destroy-on-close
    @close="handleClose"
    class="training-dialog"
  >
    <div class="p-y-3 p-x-5">
      <!-- Base Model -->
      <div class="flex items-center m-b-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.base_model_234a18cf') }}</span>
      </div>

      <div v-if="props.model" class="model-info-card m-b-4">
        <div class="flex items-center gap-3">
          <div v-if="props.model.icon" class="model-icon">
            <img :src="props.model.icon" alt="" class="w-10 h-10 rounded" />
          </div>
          <div>
            <div class="font-medium">{{ props.model.displayName || props.model.id }}</div>
            <div class="flex items-center gap-1 mt-1">
              <span :class="['s-pill', `s-pill--${props.model.phase?.toLowerCase()}`]">{{ props.model.phase }}</span>
              <span class="s-pill s-pill--muted">{{ props.model.accessMode }}</span>
            </div>
          </div>
        </div>
      </div>
      <el-select
        v-else
        v-model="selectedModelId"
        :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.select_a_base_model_1f9629b0')"
        filterable
        class="w-full m-b-4"
        :loading="loadingModels"
      >
        <el-option
          v-for="m in modelsList"
          :key="m.id"
          :label="m.displayName || m.id"
          :value="m.id"
        >
          <div class="flex items-center justify-between">
            <span>{{ m.displayName || m.id }}</span>
            <el-tag size="small" :type="m.phase === 'Ready' ? 'success' : 'info'" effect="plain">
              {{ m.phase }}
            </el-tag>
          </div>
        </el-option>
      </el-select>

      <!-- Training Type -->
      <div class="flex items-center m-b-4 m-t-6">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_type_7c6f18f5') }}</span>
      </div>

      <div class="type-tabs m-b-4">
        <button
          v-for="t in (['sft', 'rl'] as const)"
          :key="t"
          class="type-tab"
          :class="{ active: trainingType === t }"
          :disabled="configLoading"
          @click="trainingType = t"
        >
          {{ t === 'sft' ? $uiText("SFT") : $uiText("RL") }}
        </button>
      </div>

      <!-- Unsupported warning -->
      <el-alert
        v-if="currentConfig && !currentConfig.supported"
        :title="(currentConfig as any).reason || `This model does not support ${trainingType.toUpperCase()} training`"
        type="warning"
        show-icon
        :closable="false"
        class="m-b-4"
      />

      <!-- Loading -->
      <div v-if="configLoading" class="text-center p-y-8">
        <el-icon class="is-loading" :size="24"><Loading /></el-icon>
        <div class="text-gray-500 mt-2">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.loading_configuration_16a13fe0') }}</div>
      </div>

      <!-- ============ SFT Form ============ -->
      <el-form
        v-if="trainingType === 'sft' && sftConfig?.supported && !configLoading"
        ref="sftFormRef"
        :model="sftForm"
        :rules="sftFormRules"
        label-width="auto"
      >
        <!-- Dataset -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.dataset_10526894') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.job_name_1084122f')" prop="displayName">
              <el-input v-model="sftForm.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_sft_qwen3_8b_alpaca_09c8c03a')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="Dataset source">
              <el-radio-group v-model="sftForm.datasetSource" @change="onSftDatasetSourceChange">
                <el-radio-button value="registered">Registered</el-radio-button>
                <el-radio-button value="path">Absolute path</el-radio-button>
              </el-radio-group>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="24" v-if="sftForm.datasetSource === 'registered'">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.dataset_10526894')" prop="datasetId">
              <el-select
                v-model="sftForm.datasetId"
                :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.select_sft_dataset_44cf5177')"
                filterable
                class="w-full"
                :loading="datasetsLoading"
              >
                <el-option
                  v-for="ds in datasets"
                  :key="ds.datasetId"
                  :label="ds.displayName"
                  :value="ds.datasetId"
                >
                  <div class="flex justify-between items-center">
                    <span>{{ ds.displayName }}</span>
                    <span class="text-xs text-gray-400">{{ ds.totalSizeStr || '' }}</span>
                  </div>
                </el-option>
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24" v-else>
            <el-form-item label="Dataset path" prop="datasetPath">
              <el-input
                v-model="sftForm.datasetPath"
                placeholder="/wekafs/team/data/sft/my-dataset"
              />
              <div class="text-xs text-gray-400 mt-1">
                Absolute POSIX path on shared storage. The training entrypoint validates its contents.
              </div>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Training Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_configuration_eb3f1bf4') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="PEFT" prop="trainConfig.peft">
              <el-select v-model="sftForm.trainConfig.peft" class="w-full">
                <el-option v-for="opt in sftConfig.options.peftOptions" :key="opt" :label="opt" :value="opt" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.dataset_format_e7d4887d')" prop="trainConfig.datasetFormat">
              <el-select v-model="sftForm.trainConfig.datasetFormat" class="w-full">
                <el-option v-for="opt in sftConfig.options.datasetFormatOptions" :key="opt" :label="opt" :value="opt" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.train_iters_233ceb37')" prop="trainConfig.trainIters">
              <el-input-number v-model="sftForm.trainConfig.trainIters" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.global_batch_size_eb09569f')" prop="trainConfig.globalBatchSize">
              <el-input-number v-model="sftForm.trainConfig.globalBatchSize" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.micro_batch_size_1921686a')" prop="trainConfig.microBatchSize">
              <el-input-number v-model="sftForm.trainConfig.microBatchSize" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.seq_length_a6508fa1')" prop="trainConfig.seqLength">
              <el-input-number v-model="sftForm.trainConfig.seqLength" :min="1" :step="256" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.learning_rate_d06fa7ce')" prop="trainConfig.finetuneLr">
              <el-input-number v-model="sftForm.trainConfig.finetuneLr" :min="0" :step="0.00001" :precision="6" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Advanced Training Settings -->
        <el-collapse class="m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.advanced_training_settings_ded11815')" name="advanced-train">
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.min_lr_48d4fcb6')">
                  <el-input-number v-model="sftForm.trainConfig.minLr" :min="0" :step="0.00001" :precision="6" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.lr_warmup_iters_ec8798fb')">
                  <el-input-number v-model="sftForm.trainConfig.lrWarmupIters" :min="0" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.eval_interval_c37bdda6')">
                  <el-input-number v-model="sftForm.trainConfig.evalInterval" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.save_interval_eb90b3be')">
                  <el-input-number v-model="sftForm.trainConfig.saveInterval" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.precision_3dd4db5c')">
                  <el-input v-model="sftForm.trainConfig.precisionConfig" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.packed_sequence_146b1d8b')">
                  <el-switch v-model="sftForm.trainConfig.packedSequence" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.tp_size_dc1cf57f')">
                  <el-input-number v-model="sftForm.trainConfig.tensorModelParallelSize" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.pp_size_16a440d5')">
                  <el-input-number v-model="sftForm.trainConfig.pipelineModelParallelSize" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.cp_size_d40bee9a')">
                  <el-input-number v-model="sftForm.trainConfig.contextParallelSize" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.sequence_parallel_5f90a1a4')">
                  <el-switch v-model="sftForm.trainConfig.sequenceParallel" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20" v-if="sftForm.trainConfig.peft === 'lora'">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.lora_dim_55354a2c')">
                  <el-input-number v-model="sftForm.trainConfig.peftDim" :min="0" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.lora_alpha_c139485c')">
                  <el-input-number v-model="sftForm.trainConfig.peftAlpha" :min="0" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>

        <!-- Resource Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.resource_configuration_96d69044') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.image_50e19fda')" prop="image">
              <el-input v-model="sftForm.image" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_image_c7a0f1b7')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.priority_886cbff9')" prop="priority">
              <el-select v-model="sftForm.priority" class="w-full">
                <el-option v-for="opt in sftConfig.options.priorityOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.nodes_9e325452')" prop="nodeCount">
              <el-input-number v-model="sftForm.nodeCount" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.gpus_a76783e1')" prop="gpuCount">
              <el-input-number v-model="sftForm.gpuCount" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="CPU" prop="cpu">
              <el-input v-model="sftForm.cpu" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_128_46234a7c')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.memory_89c8a285')" prop="memory">
              <el-input v-model="sftForm.memory" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_1024_588bb192')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.ephemeral_storage_666e7705')">
              <el-input v-model="sftForm.ephemeralStorage" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_300_24010f1b')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Output / Export -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.output_export_a112f16f') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.export_model_after_training_bd40113b')">
              <el-switch v-model="sftForm.exportModel" />
            </el-form-item>
          </el-col>
        </el-row>
        <div class="text-xs text-gray-400 m-b-4" style="padding-left: 2px"> {{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.when_enabled_training_output_will_be_exported_to_aea5be4f') }} </div>

        <!-- Advanced Settings -->
        <el-collapse class="m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.advanced_settings_c8fef35b')" name="advanced">
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.timeout_seconds_e4ea9824')">
                  <el-input-number v-model="sftForm.timeout" :min="0" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.force_host_network_b1dd8a17')">
                  <el-switch v-model="sftForm.forceHostNetwork" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>
      </el-form>

      <!-- ============ RL Form ============ -->
      <el-form
        v-if="trainingType === 'rl' && rlConfig?.supported && !configLoading"
        ref="rlFormRef"
        :model="rlForm"
        :rules="rlFormRules"
        label-width="auto"
      >
        <!-- Strategy -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.strategy_69fb26dd') }}</span>
        </div>

        <div class="type-tabs m-b-2">
          <button
            v-for="s in rlConfig?.options.strategyOptions"
            :key="s"
            class="type-tab"
            :class="{ active: rlForm.trainConfig.strategy === s }"
            @click="rlForm.trainConfig.strategy = s"
          >
            {{ s === 'fsdp2' ? $uiText("FSDP2 (8B-32B)") : $uiText("Megatron (32B+)") }}
          </button>
        </div>

        <!-- Dataset -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.dataset_10526894') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.job_name_1084122f')" prop="displayName">
              <el-input v-model="rlForm.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_rl_qwen3_8b_grpo_881231cf')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="Dataset source">
              <el-radio-group v-model="rlForm.datasetSource" @change="onRlDatasetSourceChange">
                <el-radio-button value="registered">Registered</el-radio-button>
                <el-radio-button value="path">Absolute path</el-radio-button>
              </el-radio-group>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="24" v-if="rlForm.datasetSource === 'registered'">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.dataset_10526894')" prop="datasetId">
              <el-select
                v-model="rlForm.datasetId"
                :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.select_rlhf_dataset_e9576777')"
                filterable
                class="w-full"
                :loading="datasetsLoading"
              >
                <el-option
                  v-for="ds in datasets"
                  :key="ds.datasetId"
                  :label="ds.displayName"
                  :value="ds.datasetId"
                >
                  <div class="flex justify-between items-center">
                    <span>{{ ds.displayName }}</span>
                    <span class="text-xs text-gray-400">{{ ds.totalSizeStr || '' }}</span>
                  </div>
                </el-option>
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24" v-else>
            <el-form-item label="Dataset path" prop="datasetPath">
              <el-input
                v-model="rlForm.datasetPath"
                placeholder="/wekafs/team/data/rl/my-dataset"
              />
              <div class="text-xs text-gray-400 mt-1">
                Absolute POSIX path on shared storage. The training entrypoint validates its contents.
              </div>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Training Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_configuration_eb3f1bf4') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.algorithm_02f02485')">
              <el-select v-model="rlForm.trainConfig.algorithm" class="w-full">
                <el-option v-for="a in rlConfig?.options.algorithmOptions" :key="a" :label="a.toUpperCase()" :value="a" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.reward_type_df74fcdc')">
              <el-select v-model="rlForm.trainConfig.rewardType" class="w-full">
                <el-option v-for="r in rlConfig?.options.rewardTypeOptions" :key="r" :label="r" :value="r" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.batch_size_59e5bbb3')">
              <el-input-number v-model="rlForm.trainConfig.trainBatchSize" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.max_prompt_length_7d9aeef3')">
              <el-input-number v-model="rlForm.trainConfig.maxPromptLength" :min="1" :step="256" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.max_response_length_d0a38c93')">
              <el-input-number v-model="rlForm.trainConfig.maxResponseLength" :min="1" :step="256" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.total_epochs_61fc99dd')">
              <el-input-number v-model="rlForm.trainConfig.totalEpochs" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.learning_rate_d06fa7ce')">
              <el-input-number v-model="rlForm.trainConfig.actorLr" :min="0" :step="0.000001" :precision="8" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.grad_clip_b0342183')">
              <el-input-number v-model="rlForm.trainConfig.gradClip" :min="0" :step="0.1" :precision="2" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.use_kl_loss_3b5431d5')">
              <el-switch v-model="rlForm.trainConfig.useKlLoss" />
            </el-form-item>
          </el-col>
          <el-col :span="12" v-if="rlForm.trainConfig.useKlLoss">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.kl_loss_coef_f972170e')">
              <el-input-number v-model="rlForm.trainConfig.klLossCoef" :min="0" :step="0.001" :precision="4" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <!-- FSDP2 Settings -->
        <template v-if="rlForm.trainConfig.strategy === 'fsdp2'">
          <el-divider content-position="left">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.fsdp2_settings_7ce14513') }}</el-divider>
          <el-row :gutter="20">
            <el-col :span="12">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.param_offload_0f181492')">
                <el-switch v-model="rlForm.trainConfig.paramOffload" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.optimizer_offload_9dd17c68')">
                <el-switch v-model="rlForm.trainConfig.optimizerOffload" />
              </el-form-item>
            </el-col>
          </el-row>
          <el-row :gutter="20">
            <el-col :span="12">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.gradient_checkpointing_0da29f7a')">
                <el-switch v-model="rlForm.trainConfig.gradientCheckpointing" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.torch_compile_be73d383')">
                <el-switch v-model="rlForm.trainConfig.useTorchCompile" />
              </el-form-item>
            </el-col>
          </el-row>
        </template>

        <!-- Megatron Settings -->
        <template v-if="rlForm.trainConfig.strategy === 'megatron'">
          <el-divider content-position="left">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.megatron_settings_26963b8e') }}</el-divider>
          <el-row :gutter="20">
            <el-col :span="8">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.tp_size_dc1cf57f')">
                <el-input-number v-model="rlForm.trainConfig.megatronTpSize" :min="1" controls-position="right" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.pp_size_16a440d5')">
                <el-input-number v-model="rlForm.trainConfig.megatronPpSize" :min="1" controls-position="right" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.cp_size_d40bee9a')">
                <el-input-number v-model="rlForm.trainConfig.megatronCpSize" :min="1" controls-position="right" />
              </el-form-item>
            </el-col>
          </el-row>
          <el-row :gutter="20">
            <el-col :span="8">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.ep_size_a43fbccc')">
                <el-input-number v-model="rlForm.trainConfig.megatronEpSize" :min="1" controls-position="right" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.grad_offload_8068a156')">
                <el-switch v-model="rlForm.trainConfig.gradOffload" />
              </el-form-item>
            </el-col>
          </el-row>
        </template>

        <!-- Advanced Training Settings -->
        <el-collapse class="m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.advanced_training_settings_ded11815')" name="advanced-train">
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.mini_patch_size_6fdbdb7f')">
                  <el-input-number v-model="rlForm.trainConfig.miniPatchSize" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.micro_batch_size_gpu_fdc6d7f0')">
                  <el-input-number v-model="rlForm.trainConfig.microBatchSizePerGpu" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.rollout_n_93526406')">
                  <el-input-number v-model="rlForm.trainConfig.rolloutN" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.rollout_tp_size_aaca63b3')">
                  <el-input-number v-model="rlForm.trainConfig.rolloutTpSize" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.rollout_gpu_memory_912f3312')">
                  <el-input-number v-model="rlForm.trainConfig.rolloutGpuMemory" :min="0" :max="1" :step="0.1" :precision="2" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.ref_param_offload_9d870549')">
                  <el-switch v-model="rlForm.trainConfig.refParamOffload" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.ref_reshard_after_forward_30068ae2')">
                  <el-switch v-model="rlForm.trainConfig.refReshardAfterForward" />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.save_freq_433a1098')">
                  <el-input-number v-model="rlForm.trainConfig.saveFreq" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.test_freq_809477bc')">
                  <el-input-number v-model="rlForm.trainConfig.testFreq" :min="1" controls-position="right" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>

        <!-- Resource Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.resource_configuration_96d69044') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.image_50e19fda')" prop="image">
              <el-input v-model="rlForm.image" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.training_image_c7a0f1b7')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.priority_886cbff9')" prop="priority">
              <el-select v-model="rlForm.priority" class="w-full">
                <el-option v-for="opt in rlConfig?.options.priorityOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.nodes_9e325452')" prop="nodeCount">
              <el-input-number v-model="rlForm.nodeCount" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.gpus_node_a289b68c')" prop="gpuCount">
              <el-input-number v-model="rlForm.gpuCount" :min="1" controls-position="right" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="CPU" prop="cpu">
              <el-input v-model="rlForm.cpu" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_128_46234a7c')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.memory_89c8a285')" prop="memory">
              <el-input v-model="rlForm.memory" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_2048_9ec1278a')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.shared_memory_555ea2ea')" prop="sharedMemory">
              <el-input v-model="rlForm.sharedMemory" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_1024_588bb192')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.ephemeral_storage_666e7705')">
              <el-input v-model="rlForm.ephemeralStorage" :placeholder="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.e_g_500_bc628f9f')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Output / Export -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.output_export_a112f16f') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createtrainingdialog.export_model_after_training_bd40113b')">
              <el-switch v-model="rlForm.exportModel" />
            </el-form-item>
          </el-col>
        </el-row>
        <div class="text-xs text-gray-400 m-b-4" style="padding-left: 2px"> {{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.when_enabled_training_output_will_be_exported_in_83261717') }} </div>
      </el-form>
    </div>

    <template #footer>
      <el-button @click="handleClose">{{ $t('modelsquare.pages_modelsquare_components_createtrainingdialog.cancel_77dfd213') }}</el-button>
      <el-button
        type="primary"
        @click="handleSubmit"
        :loading="submitting"
        :disabled="configLoading || !effectiveModel || (currentConfig != null && !currentConfig.supported)"
      >
        {{ trainingType === 'sft' ? $uiText("Create SFT Job") : $uiText("Create RL Job") }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, computed, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Loading } from '@element-plus/icons-vue'
import type { FormInstance, FormRules } from 'element-plus'
import { getSftConfig, createSftJob } from '@/services/sft'
import type { SftConfigResponse, SftTrainConfig } from '@/services/sft'
import { getRlConfig, createRlJob } from '@/services/rl'
import type { RlConfigResponse, RlTrainConfig } from '@/services/rl'
import { getDatasets } from '@/services/dataset'
import type { DatasetItem } from '@/services/dataset/type'
import { getModelsList, canTrain } from '@/services/playground'
import type { PlaygroundModel } from '@/services/playground'
import { useWorkspaceStore } from '@/stores/workspace'

const props = defineProps<{
  visible: boolean
  model: PlaygroundModel | null
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  success: [workloadId: string]
}>()

const wsStore = useWorkspaceStore()

const modelsList = ref<PlaygroundModel[]>([])
const loadingModels = ref(false)
const selectedModelId = ref('')

const effectiveModel = computed<PlaygroundModel | null>(() => {
  if (props.model) return props.model
  return modelsList.value.find((m) => m.id === selectedModelId.value) || null
})

const dialogVisible = computed({
  get: () => props.visible,
  set: (val: boolean) => emit('update:visible', val),
})

const trainingType = ref<'sft' | 'rl'>('sft')
const sftFormRef = ref<FormInstance>()
const rlFormRef = ref<FormInstance>()
const configLoading = ref(false)
const datasetsLoading = ref(false)
const submitting = ref(false)
const sftConfig = ref<SftConfigResponse | null>(null)
const rlConfig = ref<RlConfigResponse | null>(null)
const datasets = ref<DatasetItem[]>([])

const currentConfig = computed(() => {
  return trainingType.value === 'sft' ? sftConfig.value : rlConfig.value
})

// ── SFT defaults & form ──

const defaultSftTrainConfig: SftTrainConfig = {
  peft: 'none',
  datasetFormat: 'alpaca',
  trainIters: 1000,
  globalBatchSize: 128,
  microBatchSize: 1,
  seqLength: 2048,
  finetuneLr: 0.0001,
  minLr: 0,
  lrWarmupIters: 50,
  evalInterval: 30,
  saveInterval: 50,
  precisionConfig: 'bf16_mixed',
  tensorModelParallelSize: 1,
  pipelineModelParallelSize: 1,
  contextParallelSize: 1,
  sequenceParallel: false,
  peftDim: 0,
  peftAlpha: 0,
  packedSequence: false,
}

const sftForm = reactive({
  displayName: '',
  datasetSource: 'registered' as 'registered' | 'path',
  datasetId: '',
  datasetPath: '',
  exportModel: true,
  image: '',
  nodeCount: 1,
  gpuCount: 8,
  cpu: '128',
  memory: '1024',
  ephemeralStorage: '300',
  priority: 1,
  trainConfig: { ...defaultSftTrainConfig },
  timeout: 0,
  forceHostNetwork: false,
})

const sftFormRules: FormRules = {
  displayName: [{ required: true, message: 'Please enter a job name', trigger: 'blur' }],
  datasetId: [
    {
      validator: (_r, _v, cb) => {
        if (sftForm.datasetSource !== 'registered') return cb()
        if (!sftForm.datasetId) return cb(new Error('Please select a dataset'))
        cb()
      },
      trigger: 'change',
    },
  ],
  datasetPath: [
    {
      validator: (_r, _v, cb) => {
        if (sftForm.datasetSource !== 'path') return cb()
        const value = (sftForm.datasetPath || '').trim()
        if (!value) return cb(new Error('Please enter a dataset path'))
        if (!value.startsWith('/')) return cb(new Error('Path must be an absolute POSIX path'))
        cb()
      },
      trigger: 'blur',
    },
  ],
  image: [{ required: true, message: 'Image is required', trigger: 'blur' }],
  nodeCount: [{ required: true, message: 'Required', trigger: 'change' }],
  gpuCount: [{ required: true, message: 'Required', trigger: 'change' }],
  cpu: [{ required: true, message: 'Required', trigger: 'blur' }],
  memory: [{ required: true, message: 'Required', trigger: 'blur' }],
}

// ── RL defaults & form ──

const defaultRlTrainConfig: RlTrainConfig = {
  algorithm: 'grpo',
  strategy: 'fsdp2',
  rewardType: 'math',
  trainBatchSize: 128,
  maxPromptLength: 1024,
  maxResponseLength: 2048,
  actorLr: 0.000001,
  miniPatchSize: 4,
  microBatchSizePerGpu: 2,
  gradClip: 1.0,
  paramOffload: false,
  optimizerOffload: false,
  gradientCheckpointing: true,
  useTorchCompile: false,
  megatronTpSize: 4,
  megatronPpSize: 1,
  megatronCpSize: 1,
  megatronEpSize: 1,
  gradOffload: false,
  useKlLoss: true,
  klLossCoef: 0.001,
  rolloutN: 8,
  rolloutTpSize: 4,
  rolloutGpuMemory: 0.4,
  refParamOffload: true,
  refReshardAfterForward: true,
  totalEpochs: 1,
  saveFreq: 50,
  testFreq: 50,
}

const rlForm = reactive({
  displayName: '',
  datasetSource: 'registered' as 'registered' | 'path',
  datasetId: '',
  datasetPath: '',
  exportModel: true,
  image: '',
  nodeCount: 2,
  gpuCount: 8,
  cpu: '128',
  memory: '2048',
  sharedMemory: '1024',
  ephemeralStorage: '500',
  priority: 1,
  trainConfig: { ...defaultRlTrainConfig },
})

const rlFormRules: FormRules = {
  displayName: [{ required: true, message: 'Please enter a job name', trigger: 'blur' }],
  datasetId: [
    {
      validator: (_r, _v, cb) => {
        if (rlForm.datasetSource !== 'registered') return cb()
        if (!rlForm.datasetId) return cb(new Error('Please select a dataset'))
        cb()
      },
      trigger: 'change',
    },
  ],
  datasetPath: [
    {
      validator: (_r, _v, cb) => {
        if (rlForm.datasetSource !== 'path') return cb()
        const value = (rlForm.datasetPath || '').trim()
        if (!value) return cb(new Error('Please enter a dataset path'))
        if (!value.startsWith('/')) return cb(new Error('Path must be an absolute POSIX path'))
        cb()
      },
      trigger: 'blur',
    },
  ],
  image: [{ required: true, message: 'Image is required', trigger: 'blur' }],
  nodeCount: [{ required: true, message: 'Required', trigger: 'change' }],
  gpuCount: [{ required: true, message: 'Required', trigger: 'change' }],
  cpu: [{ required: true, message: 'Required', trigger: 'blur' }],
  memory: [{ required: true, message: 'Required', trigger: 'blur' }],
}

// ── Config loading ──

const fetchModels = async () => {
  loadingModels.value = true
  try {
    const res = (await getModelsList({ workspace: wsStore.currentWorkspaceId })) as unknown as {
      items: PlaygroundModel[]
    }
    modelsList.value = (res.items || []).filter(canTrain)
  } catch {
    ElMessage.error(localizeUiText("Failed to load models"))
  } finally {
    loadingModels.value = false
  }
}

const loadConfig = async () => {
  if (!props.visible || !effectiveModel.value?.id) return

  if (trainingType.value === 'sft') {
    if (!sftConfig.value) {
      await loadSftConfig()
    } else if (sftConfig.value.supported && sftForm.datasetSource === 'registered') {
      await loadDatasets(sftConfig.value.datasetFilter, { notifyOnError: true })
    }
  } else {
    if (!rlConfig.value) {
      await loadRlConfig()
    } else if (rlConfig.value.supported && rlForm.datasetSource === 'registered') {
      await loadDatasets(rlConfig.value.datasetFilter, { notifyOnError: true })
    }
  }
}

const loadSftConfig = async () => {
  if (!effectiveModel.value?.id) return
  configLoading.value = true
  try {
    const res = await getSftConfig(effectiveModel.value.id, wsStore.currentWorkspaceId || '')
    sftConfig.value = res as unknown as SftConfigResponse
    if (sftConfig.value.supported) {
      const d = sftConfig.value.defaults
      sftForm.exportModel = d.exportModel
      sftForm.image = d.image
      sftForm.nodeCount = d.nodeCount
      sftForm.gpuCount = d.gpuCount
      sftForm.cpu = d.cpu
      sftForm.memory = d.memory.replace(/Gi$/i, '')
      sftForm.ephemeralStorage = d.ephemeralStorage.replace(/Gi$/i, '')
      sftForm.priority = d.priority
      sftForm.trainConfig = { ...d.trainConfig }
      // Initial dataset load must not block the form — surface errors only when
      // the user actually switches back to Registered mode.
      await loadDatasets(sftConfig.value.datasetFilter, { notifyOnError: false })
    }
  } catch (error) {
    ElMessage.error(localizeUiText("Failed to load SFT configuration"))
    console.error('Failed to load SFT config:', error)
  } finally {
    configLoading.value = false
  }
}

const loadRlConfig = async (strategy?: string) => {
  if (!effectiveModel.value?.id) return
  configLoading.value = true
  try {
    const res = await getRlConfig(effectiveModel.value.id, {
      workspace: wsStore.currentWorkspaceId || '',
      strategy: strategy || rlForm.trainConfig.strategy,
    })
    rlConfig.value = res as unknown as RlConfigResponse
    if (rlConfig.value.supported && rlConfig.value.defaults) {
      const d = rlConfig.value.defaults
      rlForm.image = d.image
      rlForm.nodeCount = d.nodeCount
      rlForm.gpuCount = d.gpuCount
      rlForm.cpu = d.cpu
      rlForm.memory = d.memory.replace(/[Gi]+$/i, '')
      rlForm.sharedMemory = d.sharedMemory.replace(/[TGi]+$/i, '')
      rlForm.ephemeralStorage = d.ephemeralStorage.replace(/[Gi]+$/i, '')
      rlForm.exportModel = d.exportModel
      rlForm.priority = d.priority
      rlForm.trainConfig = { ...d.trainConfig }
      await loadDatasets(rlConfig.value.datasetFilter, { notifyOnError: false })
    }
  } catch (error) {
    ElMessage.error(localizeUiText("Failed to load RL configuration"))
    console.error('Failed to load RL config:', error)
  } finally {
    configLoading.value = false
  }
}

const loadDatasets = async (
  filter: { datasetType: string; workspace: string },
  opts: { notifyOnError?: boolean } = {},
) => {
  datasetsLoading.value = true
  try {
    const res = await getDatasets({
      datasetType: filter.datasetType,
      workspace: filter.workspace || wsStore.currentWorkspaceId,
    })
    datasets.value =
      (res as unknown as { items: DatasetItem[] }).items?.filter((d) => d.status === 'Ready') || []
  } catch (error) {
    console.error('Failed to load datasets:', error)
    if (opts.notifyOnError) {
      ElMessage.error(localizeUiText("Failed to load datasets"))
    }
  } finally {
    datasetsLoading.value = false
  }
}

const onSftDatasetSourceChange = async (value: string) => {
  if (value !== 'registered' || !sftConfig.value?.supported) return
  if (datasets.value.length === 0) {
    await loadDatasets(sftConfig.value.datasetFilter, { notifyOnError: true })
  }
}

const onRlDatasetSourceChange = async (value: string) => {
  if (value !== 'registered' || !rlConfig.value?.supported) return
  if (datasets.value.length === 0) {
    await loadDatasets(rlConfig.value.datasetFilter, { notifyOnError: true })
  }
}

// ── Watchers ──

watch(
  () => props.visible,
  async (val) => {
    if (!val) return
    if (props.model) {
      await loadConfig()
    } else {
      await fetchModels()
    }
  },
)

watch(selectedModelId, async (id) => {
  if (!id) return
  sftConfig.value = null
  rlConfig.value = null
  await loadConfig()
})

watch(trainingType, async () => {
  if (!props.visible || !effectiveModel.value) return
  await loadConfig()
})

watch(
  () => rlForm.trainConfig.strategy,
  async (newStrategy, oldStrategy) => {
    if (configLoading.value || !props.visible) return
    if (trainingType.value === 'rl' && newStrategy !== oldStrategy && rlConfig.value) {
      const savedName = rlForm.displayName
      const savedDataset = rlForm.datasetId
      await loadRlConfig(newStrategy)
      rlForm.displayName = savedName
      rlForm.datasetId = savedDataset
    }
  },
)

// ── Submit ──

const handleSubmit = async () => {
  if (trainingType.value === 'sft') {
    await submitSftJob()
  } else {
    await submitRlJob()
  }
}

const submitSftJob = async () => {
  if (!sftFormRef.value || !effectiveModel.value) return
  await sftFormRef.value.validate(async (valid) => {
    if (!valid) return
    submitting.value = true
    try {
      const source = sftForm.datasetSource
      const res = await createSftJob({
        displayName: sftForm.displayName,
        modelId: effectiveModel.value!.id,
        datasetSource: source,
        datasetId: source === 'registered' ? sftForm.datasetId : undefined,
        datasetPath: source === 'path' ? sftForm.datasetPath.trim() : undefined,
        workspace: wsStore.currentWorkspaceId || '',
        exportModel: sftForm.exportModel,
        image: sftForm.image,
        nodeCount: sftForm.nodeCount,
        gpuCount: sftForm.gpuCount,
        cpu: sftForm.cpu,
        memory: `${sftForm.memory}Gi`,
        ephemeralStorage: `${sftForm.ephemeralStorage}Gi`,
        priority: sftForm.priority,
        trainConfig: { ...sftForm.trainConfig },
        timeout: sftForm.timeout || undefined,
        forceHostNetwork: sftForm.forceHostNetwork || undefined,
      })
      const result = res as unknown as { workloadId: string }
      ElMessage.success(localizeUiText("SFT job created successfully"))
      emit('success', result.workloadId)
      handleClose()
    } catch (error) {
      console.error('Failed to create SFT job:', error)
      ElMessage.error((error as Error).message || localizeUiText("Failed to create SFT job"))
    } finally {
      submitting.value = false
    }
  })
}

const submitRlJob = async () => {
  if (!rlFormRef.value || !effectiveModel.value) return
  await rlFormRef.value.validate(async (valid) => {
    if (!valid) return
    submitting.value = true
    try {
      const source = rlForm.datasetSource
      const res = await createRlJob({
        displayName: rlForm.displayName,
        modelId: effectiveModel.value!.id,
        datasetSource: source,
        datasetId: source === 'registered' ? rlForm.datasetId : undefined,
        datasetPath: source === 'path' ? rlForm.datasetPath.trim() : undefined,
        workspace: wsStore.currentWorkspaceId || '',
        exportModel: rlForm.exportModel,
        image: rlForm.image,
        nodeCount: rlForm.nodeCount,
        gpuCount: rlForm.gpuCount,
        cpu: rlForm.cpu,
        memory: `${rlForm.memory}Gi`,
        sharedMemory: `${rlForm.sharedMemory}Gi`,
        ephemeralStorage: `${rlForm.ephemeralStorage}Gi`,
        priority: rlForm.priority,
        trainConfig: { ...rlForm.trainConfig },
      })
      const result = res as unknown as { workloadId: string }
      ElMessage.success(localizeUiText("RL job created successfully"))
      emit('success', result.workloadId)
      handleClose()
    } catch (error) {
      console.error('Failed to create RL job:', error)
      ElMessage.error((error as Error).message || localizeUiText("Failed to create RL job"))
    } finally {
      submitting.value = false
    }
  })
}

const handleClose = () => {
  sftFormRef.value?.resetFields()
  rlFormRef.value?.resetFields()
  sftConfig.value = null
  rlConfig.value = null
  datasets.value = []
  trainingType.value = 'sft'
  selectedModelId.value = ''
  modelsList.value = []
  sftForm.displayName = ''
  sftForm.datasetSource = 'registered'
  sftForm.datasetId = ''
  sftForm.datasetPath = ''
  rlForm.displayName = ''
  rlForm.datasetSource = 'registered'
  rlForm.datasetId = ''
  rlForm.datasetPath = ''
  Object.assign(sftForm.trainConfig, defaultSftTrainConfig)
  Object.assign(rlForm.trainConfig, defaultRlTrainConfig)
  emit('update:visible', false)
}
</script>

<style scoped lang="scss">
.model-info-card {
  padding: 12px 16px;
  background: var(--el-fill-color-light);
  border-radius: 8px;
  border: 1px solid var(--el-border-color-lighter);
}

.training-dialog :deep(.el-dialog__body) {
  max-height: 65vh;
  overflow-y: auto;
}

:deep(.el-input-number) {
  width: 100%;
}

:deep(.el-form-item) {
  margin-bottom: 18px;
}

// Status pills (matching outer card style)
.s-pill {
  display: inline-block;
  font-size: 11px;
  line-height: 1;
  padding: 3px 8px;
  border-radius: 10px;
  font-weight: 500;
  border: 1px solid transparent;

  &--ready, &--running {
    color: #5cb77a;
    background: rgba(92, 183, 122, 0.1);
    border-color: rgba(92, 183, 122, 0.2);
  }
  &--pending {
    color: #c8973e;
    background: rgba(200, 151, 62, 0.1);
    border-color: rgba(200, 151, 62, 0.2);
  }
  &--failed {
    color: #cf6a6a;
    background: rgba(207, 106, 106, 0.1);
    border-color: rgba(207, 106, 106, 0.2);
  }
  &--muted {
    color: #8c8f94;
    background: rgba(140, 143, 148, 0.08);
    border-color: rgba(140, 143, 148, 0.15);
  }
}

// Training type / strategy tab buttons
.type-tabs {
  display: inline-flex;
  gap: 0;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--el-border-color-lighter);
}

.type-tab {
  padding: 7px 20px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  border: none;
  background: transparent;
  color: var(--el-text-color-secondary);
  transition: all 0.2s;
  position: relative;

  & + .type-tab {
    border-left: 1px solid var(--el-border-color-lighter);
  }

  &:hover:not(:disabled) {
    color: var(--el-color-primary);
  }

  &.active {
    background: var(--el-color-primary);
    color: #fff;
  }

  &:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }
}
</style>
