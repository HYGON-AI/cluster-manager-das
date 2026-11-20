<template>
  <el-drawer
    :model-value="visible"
    :title="`${props.action} PyTorch Job`"
    :close-on-click-modal="false"
    size="820px"
    :before-close="cancelAdd"
    destroy-on-close
    direction="rtl"
    :z-index="100000"
    append-to-body
    class="training-drawer"
    @open="onOpen"
  >
    <!-- Middle content area: scrollable -->
    <div class="drawer-body">
      <el-form
        ref="ruleFormRef"
        :model="form"
        :rules="rules"
        label-width="120px"
        :validate-on-rule-change="false"
      >
        <!-- ===== Basic Information ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('native_zh.b122f813d5') }}</div>
              <div class="section-subtitle">{{ $t('native_zh.3b7aba5707') }}</div>
            </div>
          </div>

          <el-row :gutter="16">
            <el-col :span="16">
              <el-form-item :label="$t('training.pages_training_components_adddialog.name_6ae99955')" prop="displayName" data-tour="training-field-name">
                <el-input v-model="form.displayName" :disabled="isEdit" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item :label="$t('training.pages_training_components_adddialog.priority_3345867e')">
                <el-select v-model="form.priority" :placeholder="$t('training.pages_training_components_adddialog.priority_3345867e')" :disabled="isLimited">
                  <el-option :label="$t('training.pages_training_components_adddialog.low_a124947c')" :value="0" />
                  <el-option :label="$t('training.pages_training_components_adddialog.medium_d404968e')" :value="1" />
                  <el-option
                    :label="$t('training.pages_training_components_adddialog.high_b1a5954a')"
                    :value="2"
                    v-if="isManager || store.isCurrentWorkspaceAdmin()"
                  />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-form-item :label="$t('training.pages_training_components_adddialog.description_cb329146')">
            <el-input v-model="form.description" type="textarea" :rows="2" />
          </el-form-item>

          <el-form-item :label="$t('native_zh.712aff23eb')" data-tour="training-field-entrypoint">
            <el-segmented
              v-model="form.entrypointMode"
              :options="entrypointModeOptions"
              :disabled="isLimited"
              class="entrypoint-mode"
            />
          </el-form-item>

          <template v-if="form.entrypointMode === 'script'">
            <el-form-item :label="$t('native_zh.b4e21a28ff')" prop="scriptPath">
              <el-input
                v-model="form.scriptPath"
                :placeholder="$t('native_zh.1a80f48e7a')"
                :disabled="isLimited"
                clearable
              />
            </el-form-item>
            <el-form-item :label="$t('native_zh.959dab66e2')" prop="logRoot">
              <el-input
                v-model="form.logRoot"
                :placeholder="$t('native_zh.4e91377a24')"
                :disabled="isLimited"
                clearable
              />
            </el-form-item>
            <div class="entrypoint-notice" role="note">
              <div class="entrypoint-notice__title">{{ $t('native_zh.722732af4b') }}</div>
              <div class="entrypoint-notice__line"> {{ $t('training.pages_training_components_adddialog.train_sh_0fccf27f') }} </div>
              <div class="entrypoint-notice__line"> {{ $t('training.pages_training_components_adddialog.tokenizer_c1a3555f') }} </div>
              <div class="entrypoint-notice__line"> {{ $t('training.pages_training_components_adddialog.nnodes_node_rank_master_addr_master_port_gpus_b707d2f9') }} </div>
              <div class="entrypoint-notice__line"> {{ $t('native_zh.719de80d7f') }} </div>
              <div class="entrypoint-notice__line"> {{ $t('training.pages_training_components_adddialog.dispatch_n_pod_log_dispatch_40c8d104') }} </div>
            </div>
          </template>

          <template v-else>
            <el-form-item :label="$t('native_zh.1ea645dd58')" prop="entryPoint">
              <el-input
                v-model="form.entryPoint"
                type="textarea"
                :rows="5"
                :disabled="isLimited"
                :placeholder="$t('native_zh.70908aa4ea')"
              />
              <div class="entrypoint-field-help"> {{ $t('training.pages_training_components_adddialog.nccl_e39f7e90') }} </div>
            </el-form-item>
          </template>

          <el-form-item :label="$t('training.pages_training_components_adddialog.image_0e762927')" prop="image" data-tour="training-field-image">
            <ImageInput v-model="form.image" :disabled="isLimited" />
          </el-form-item>

          <template v-if="!isEdit">
            <el-form-item :label="$t('training.pages_training_components_adddialog.tensorboard_6418b24f')" data-tour="training-field-tensorboard">
              <div class="inline-setting">
                <el-switch v-model="form.tensorBoardEnabled" />
                <span class="inline-setting__help"> {{ $t('training.pages_training_components_adddialog.tensorboard_ef2ff720') }} </span>
              </div>
            </el-form-item>
            <el-form-item
              v-if="form.tensorBoardEnabled"
              :label="$t('training.pages_training_components_adddialog.tensorboard_1bb10143')"
              prop="tensorBoardLogDir"
              data-tour="training-field-tensorboard-logdir"
            >
              <el-input
                v-model="form.tensorBoardLogDir"
                placeholder="/public/home/user/project/output/tensorboard"
              />
              <div class="entrypoint-field-help"> {{ $t('training.pages_training_components_adddialog.safe_ab8c7be7') }} </div>
            </el-form-item>
            <WorkloadNotificationFields
              v-model:enabled="form.notificationEnabled"
              v-model:webhook-url="form.notificationWebhookUrl"
              v-model:interval-minutes="form.notificationIntervalMinutes"
              :available="notificationAvailable"
              :capability-message="notificationCapabilityMessage"
              :testing="notificationTesting"
              @test="testNotification"
            />
          </template>
        </div>

        <!-- ===== Resource ===== -->
        <div class="section-card" data-tour="training-field-resource">
          <div class="section-header">
            <div class="section-bar"></div>
            <div class="flex-1 flex items-center justify-between">
              <div>
                <div class="section-title">{{ $t('training.pages_training_components_adddialog.resource_021493f3') }}</div>
                <div class="section-subtitle"> {{ $t('training.pages_training_components_adddialog.choose_replicas_nodes_and_allocate_cpu_gpu_and_96f91724') }} </div>
              </div>
              <el-segmented
                class="form-seg"
                v-if="!(isEdit && form.resourceType === 'nodes')"
                v-model="form.resourceType"
                :options="
                  isEdit && form.resourceType === 'replicas' ? ['replicas'] : ['replicas', 'nodes']
                "
              />
            </div>
          </div>

          <el-text class="mx-1 mb-2 block" size="small" type="info" v-if="isEdit">
            <el-icon class="mr-1"><InfoFilled /></el-icon>{{ REPLICA_INFO }}
          </el-text>

          <el-row :gutter="16">
            <!-- Replicas / nodes selection -->
            <el-col :span="24" v-if="form.resourceType === 'replicas'">
              <el-form-item :label="$t('training.pages_training_components_adddialog.replicas_5c9d14b2')" prop="resource.replica">
                <el-input
                  v-model.number="form.resource.replica"
                  :placeholder="placeholders.replica"
                  :disabled="isEdit"
                />
              </el-form-item>
            </el-col>

            <el-col :span="24" v-if="form.resourceType === 'replicas'">
              <el-form-item :label="$t('training.pages_training_components_adddialog.excludednodes_e4600e10')">
                <el-select
                  v-model="form.excludedNodes"
                  multiple
                  clearable
                  filterable
                  collapse-tags
                  collapse-tags-tooltip
                  :max-collapse-tags="5"
                  :disabled="isEdit"
                  :placeholder="$t('training.pages_training_components_adddialog.select_or_paste_nodes_to_exclude_comma_separated_005b2fb5')"
                  ref="excludedNodesSelectRef"
                  :filter-method="filterExcludedNodes"
                  :loading="nodesLoading"
                  @visible-change="
                    async (visible: boolean) => {
                      if (visible) await fetchNodesOnDropdown()
                      handleExcludedNodesVisibleChange(excludedNodesSelectRef, visible)
                    }
                  "
                >
                  <el-option
                    v-for="n in filteredExcludedNodeOptions"
                    :key="n.nodeId"
                    :label="n.nodeId"
                    :value="n.nodeId"
                  >
                    <div class="flex items-center justify-between w-full">
                      <div class="truncate">
                        <span>{{ n.nodeId }}</span>
                        <span
                          v-if="excludedNodesSearchQuery && n.internalIP"
                          class="text-gray-400 text-xs ml-2"
                        >
                          ({{ n.internalIP }})
                        </span>
                      </div>
                      <el-tag
                        :type="n.available ? 'success' : 'danger'"
                        size="small"
                        effect="plain"
                      >
                        {{ n.available ? $uiText("Available") : $uiText("Unavailable") }}
                      </el-tag>
                    </div>
                  </el-option>
                </el-select>
              </el-form-item>
            </el-col>

            <el-col :span="24" v-if="!isEdit && form.resourceType === 'nodes'">
              <el-form-item :label="$t('training.pages_training_components_adddialog.nodes_00455006')" prop="nodeList">
                <div class="node-select-wrapper">
                  <el-select
                    v-model="form.nodeList"
                    multiple
                    clearable
                    filterable
                    collapse-tags
                    collapse-tags-tooltip
                    :max-collapse-tags="5"
                    :placeholder="$t('training.pages_training_components_adddialog.select_or_paste_nodes_comma_separated_7bcd8724')"
                    ref="nodeSelectRef"
                    :loading="nodesLoading"
                    @visible-change="
                      async (visible: boolean) => {
                        if (visible) await fetchNodesOnDropdown()
                        handleNodesVisibleChange(nodeSelectRef, visible)
                      }
                    "
                  >
                    <el-option
                      v-for="n in nodeOptions"
                      :key="n.value"
                      :label="n.label"
                      :value="n.value"
                    >
                      <div class="flex items-center justify-between w-full">
                        <span class="truncate">{{ n.label }}</span>
                        <el-tag
                          :type="n.available ? 'success' : 'danger'"
                          size="small"
                          effect="plain"
                        >
                          {{ n.available ? $uiText("Available") : $uiText("Unavailable") }}
                        </el-tag>
                      </div>
                    </el-option>
                  </el-select>
                </div>
              </el-form-item>
            </el-col>

            <!-- Resource 2x2 grid -->
            <el-col :span="12">
              <el-form-item :label="$t('training.pages_training_components_adddialog.cpu_ca49ca4b')" prop="resource.cpu">
                <el-input
                  v-model="form.resource.cpu"
                  :placeholder="placeholders.cpu"
                  :disabled="isLimited"
                />
              </el-form-item>
            </el-col>
            <el-col :span="12" v-if="!flavorMaxVal || flavorMaxVal['hygon.com/hcu']">
              <el-form-item :label="$t('training.pages_training_components_adddialog.gpu_7786424b')">
                <el-input
                  v-model="form.resource.gpu"
                  :placeholder="placeholders.gpu"
                  :disabled="isLimited"
                />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('training.pages_training_components_adddialog.memory_81c5d49b')" prop="resource.memory">
                <el-input
                  v-model="form.resource.memory"
                  :placeholder="placeholders.memory"
                  :disabled="isLimited"
                >
                  <template #append>{{ $t('training.pages_training_components_adddialog.gi_20c7b482') }}</template>
                </el-input>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('training.pages_training_components_adddialog.ephemeral_3d014762')" prop="resource.ephemeralStorage">
                <el-input
                  v-model="form.resource.ephemeralStorage"
                  :placeholder="placeholders.ephemeralStorage"
                  :disabled="isLimited"
                >
                  <template #append>{{ $t('training.pages_training_components_adddialog.gi_20c7b482') }}</template>
                </el-input>
              </el-form-item>
            </el-col>
            <el-col :span="24">
              <el-form-item :label="$t('training.pages_training_components_adddialog.ib_shca_4888c254')">
                <div class="w-full">
                  <el-radio-group v-model="form.rdmaMode" :disabled="isEdit">
                    <el-radio-button value="Selected">{{ $t('training.pages_training_components_adddialog.ib_shca_97d5e6da') }}</el-radio-button>
                    <el-radio-button value="Disabled">{{ $t('training.pages_training_components_adddialog.tcp_7ec05b6c') }}</el-radio-button>
                  </el-radio-group>
                  <el-select
                    v-if="form.rdmaMode === 'Selected'"
                    v-model="form.rdmaResourceNames"
                    class="w-full mt-2"
                    multiple
                    filterable
                    collapse-tags
                    collapse-tags-tooltip
                    :loading="rdmaLoading"
                    :disabled="isEdit"
                    :placeholder="$t('training.pages_training_components_adddialog.ib_0fef0374')"
                  >
                    <el-option
                      v-for="item in rdmaOptions"
                      :key="item.name"
                      :label="`${item.name} (min ${item.minAllocatable})`"
                      :value="item.name"
                    />
                  </el-select>
                  <el-alert
                    v-if="form.rdmaMode === 'Selected' && !rdmaLoading && !rdmaOptions.length"
                    class="mt-2"
                    type="warning"
                    :closable="false"
                    :title="$t('training.pages_training_components_adddialog.ib_shca_tcp_rdma_device_plugin_7df41746')"
                  />
                  <el-text v-else size="small" type="info" class="block mt-1"> {{ $t('training.pages_training_components_adddialog.master_worker_1_d6592f5a') }} </el-text>
                </div>
              </el-form-item>
            </el-col>
          </el-row>

          <div v-if="persistentStoragePaths" class="persistent-storage-hint">
            <el-icon class="mr-1"><InfoFilled /></el-icon>
            <span>{{ $t('training.pages_training_components_adddialog.persistentstoragepath_eba45952') }} {{ persistentStoragePaths }}</span>
          </div>
        </div>

        <!-- ===== Advanced Options (collapsible) ===== -->
        <div class="section-card">
          <!-- Card header: click entire row to expand/collapse -->
          <div
            class="section-header section-header--clickable"
            @click="advancedOpen = !advancedOpen"
          >
            <div class="section-bar"></div>
            <div class="flex-1">
              <div class="section-title">{{ $t('training.pages_training_components_adddialog.advanced_options_a73a2cee') }}</div>
              <div class="section-subtitle">{{ $t('training.pages_training_components_adddialog.retry_timeout_scheduler_and_metadata_3cb11f84') }}</div>
            </div>
            <el-icon :class="['section-chevron', { 'is-open': advancedOpen }]">
              <ArrowRight />
            </el-icon>
          </div>

          <!-- Expanded content -->
          <transition name="fade-slide">
            <div v-show="advancedOpen" class="advanced-body">
              <el-row :gutter="16">
                <!-- hangCheck -->
                <el-col :span="12" v-if="!isEdit">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.hangcheck_c1038330')">
                    <el-switch v-model="form.isSupervised" class="mr-2" />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.hangcheck_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- preheat -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.preheat_2326f2af')">
                    <el-switch v-model="form.preheat" :disabled="isEdit" class="mr-2" />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.preheat_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- nodesAffinity -->
                <el-col
                  :span="12"
                  v-if="
                    !isEdit &&
                    (form.resourceType === 'nodes' ||
                      props.action === 'Clone' ||
                      props.action === 'Resume')
                  "
                >
                  <el-form-item :label="$t('training.pages_training_components_adddialog.nodesaffinity_fed95312')">
                    <el-radio-group v-model="form.nodesAffinity" size="small">
                      <el-radio-button
                        value=""
                        :disabled="form.resourceType === 'nodes' && !clonedLastNodes.length"
                        >{{ $t('training.pages_training_components_adddialog.disabled_f4f4473d') }}</el-radio-button
                      >
                      <el-radio-button value="required">{{ $t('training.pages_training_components_adddialog.required_eed6bfb4') }}</el-radio-button>
                      <el-radio-button value="preferred">{{ $t('training.pages_training_components_adddialog.preferred_0a3e0d9c') }}</el-radio-button>
                    </el-radio-group>
                    <el-text size="small" type="info" class="ml-2">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ NODES_AFFINITY_INFO }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <el-col :span="12" v-if="!isEdit">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.forcehostnetwork_68ab1ac1')">
                    <el-switch v-model="form.forceHostNetwork" class="mr-2" />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.forcehostnetwork_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- autoRecovery -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.autorecovery_6daf2d2e')">
                    <el-switch v-model="isRetry" :disabled="isLimited" class="mr-2" />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.autorecovery_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- maxRetry -->
                <el-col :span="12" v-if="isRetry">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.maxretry_826a76b6')">
                    <el-input-number
                      v-model.number="form.maxRetry"
                      :min="0"
                      :max="50"
                      :step="1"
                      :disabled="isLimited"
                      class="w-[120px] mr-2"
                    />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ RETRY_TIMES_INFO }}
                    </el-text>
                  </el-form-item>
                </el-col>
                <el-col :span="12" v-else />

                <!-- timeout -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.timeout_56d3c949')">
                    <el-input-number
                      v-model.number="form.timeout"
                      :min="0"
                      :step="1"
                      class="w-[160px] mr-2"
                    />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.timeout_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- schedulerTime -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.schedulertime_8a44ec93')">
                    <ShanghaiDatePicker
                      v-model="form.schedulerTime"
                      type="datetime"
                      :placeholder="$t('training.pages_training_components_adddialog.pick_scheduler_time_0bcd8b0a')"
                      format="YYYY-MM-DD HH:mm:ss"
                      value-format="YYYY-MM-DD HH:mm"
                      date-format="MMM DD, YYYY"
                      time-format="HH:mm"
                      :disabled-date="disabledDate"
                      :disabled-hours="disabledHours"
                      :disabled-minutes="disabledMinutes"
                      :disabled-seconds="disabledSeconds"
                      :default-time="midnightDefault"
                      :disabled="isLimited"
                    />
                    <el-text size="small" type="info" class="ml-2">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ $t('training.pages_training_components_adddialog.schedulertime_help') }}
                    </el-text>
                  </el-form-item>
                </el-col>

                <!-- dependencies -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.dependencies_495117c3')">
                    <el-select
                      v-model="form.dependencies"
                      multiple
                      clearable
                      filterable
                      collapse-tags
                      collapse-tags-tooltip
                      :max-collapse-tags="5"
                      :disabled="isEdit"
                      :placeholder="$t('training.pages_training_components_adddialog.select_one_or_more_dependencies_c96c5a1b')"
                    >
                      <el-option
                        v-for="n in wlOptions"
                        :key="n.value"
                        :label="n.label"
                        :value="n.value"
                      />
                    </el-select>
                  </el-form-item>
                </el-col>

                <!-- Workspace -->
                <el-col :span="12" v-if="props.action === 'Clone'">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.workspace_4ca0a75c')">
                    <el-select v-model="targetWorkspaceId" class="w-[200px]">
                      <el-option
                        v-for="ws in store.items"
                        :key="ws.workspaceId"
                        :label="ws.workspaceName"
                        :value="ws.workspaceId"
                      />
                    </el-select>
                  </el-form-item>
                </el-col>

                <!-- secret -->
                <el-col :span="12">
                  <el-form-item :label="$t('training.pages_training_components_adddialog.secret_e5e9fa1b')" prop="secretIds">
                    <el-select
                      v-model="form.secretIds"
                      multiple
                      :disabled="isEdit"
                      :placeholder="$t('training.pages_training_components_adddialog.please_select_secrets_4a9efd61')"
                    >
                      <el-option
                        v-for="item in secretOptions"
                        :key="item.value"
                        :label="item.label"
                        :value="item.value"
                      />
                    </el-select>
                  </el-form-item>
                </el-col>
              </el-row>

              <el-divider border-style="dashed" class="kv-divider" />

              <!-- labels / env full width -->
              <el-form-item :label="$t('training.pages_training_components_adddialog.labels_c7775e92')" v-if="!isEdit" class="kv-full">
                <KeyValueList
                  v-model="form.labelList"
                  :max="20"
                  keyMode="input"
                  info="Add up to 20 labels"
                  :validate="true"
                />
              </el-form-item>

              <el-form-item :label="$t('training.pages_training_components_adddialog.env_vars_c5c2372c')" class="kv-full">
                <KeyValueList
                  v-model="form.envList"
                  :max="20"
                  keyMode="input"
                  info="Add up to 20 envs"
                  :disabled="isLimited"
                />
              </el-form-item>
            </div>
          </transition>
        </div>
      </el-form>
    </div>

    <!-- Footer fixed at bottom -->
    <template #footer>
      <div class="drawer-footer">
        <el-button @click="cancelAdd">{{ $t('training.pages_training_components_adddialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="onSubmit(ruleFormRef)"> {{ $t('training.pages_training_components_adddialog.confirm_04a21221') }} </el-button>
      </div>
    </template>
  </el-drawer>
</template>

<script lang="ts" setup>
import ShanghaiDatePicker from '@/components/ShanghaiDatePicker'

import { formatDisplayTime } from '@/utils/displayTime'
import { uiText as localizeUiText } from '@/i18n/locale'

import {
  defineProps,
  defineEmits,
  reactive,
  watch,
  ref,
  computed,
  nextTick,
  unref,
  toRef,
} from 'vue'
import {
  addWorkload,
  getNodeFlavorAvail,
  getWorkloadDetail,
  editWorkload,
  discoverRdmaResources,
  getTrainingNotificationCapabilities,
  getTrainingNotification,
  createTrainingNotificationTest,
  getTrainingNotificationTest,
} from '@/services/workload/index'
import { getWorkspaceDetail } from '@/services/workspace/index'
import { getNodesList, getImagesList, getWorkloadsList } from '@/services'
import { useSecrets, useSelectPaste } from '@/composables'
import {
  type FormInstance,
  type FormItemRule,
  type FormRules,
  ElMessage,
  ElMessageBox,
} from 'element-plus'
import { useWorkspaceStore } from '@/stores/workspace'
import KeyValueList from '@/components/Base/KeyValueList.vue'
import ImageInput from '@/components/Base/ImageInput.vue'
import WorkloadNotificationFields from '@/components/Workload/WorkloadNotificationFields.vue'
import {
  byte2Gi,
  convertKeyValueMapToList,
  convertListToKeyValueMap,
  copyText,
} from '@/utils/index'
import { InfoFilled, CopyDocument, ArrowRight } from '@element-plus/icons-vue'
import { useUserStore } from '@/stores/user'
import { encodeToBase64String, toUTCISOString, decodeScheduleFromApi } from '@/utils'
import { debounce } from 'lodash'
import { useDatetimeLimit } from '@/composables/useDatetimeLimit'
import dayjs from 'dayjs'

const props = withDefaults(
  defineProps<{
    visible: boolean
    wlid?: string
    action: string
    limitedEdit?: boolean
  }>(),
  { limitedEdit: false },
)
const emit = defineEmits(['update:visible', 'success'])

const isEdit = computed(() => props.action === 'Edit')
const isLimited = computed(() => isEdit.value && props.limitedEdit)
const cachedUseWorkspaceStorage = ref<boolean | undefined>(undefined)

const store = useWorkspaceStore()
const userStore = useUserStore()
const isManager = computed(() => userStore.isManager)

const nodeOptions = ref([] as Array<{ label: string; value: string; available: boolean }>)
const excludedNodeOptions = ref(
  [] as Array<{ nodeId: string; available: boolean; internalIP?: string }>,
)
const imageOptions = ref([] as Array<{ id: number; tag: string }>)
const wlOptions = ref([] as Array<{ label: string; value: string }>)
// Use composable to fetch secrets
const { secretOptions, fetchSecrets } = useSecrets('image')
const nodeSelectRef = ref()
const excludedNodesSelectRef = ref()
const excludedNodesSearchQuery = ref('')
const nodesLoading = ref(false)
const rdmaLoading = ref(false)
const rdmaOptions = ref<Array<{ name: string; minAllocatable: string; requestPerGpuPod: 1 }>>([])

const RETRY_TIMES_INFO = 'Maximum retries:50'
const NODES_AFFINITY_INFO = 'Node affinity: Required (strict) or Preferred (best-effort)'
// const LABEL_INFO = 'schedule the workload to nodes with label, e.g. kubernetes.io/hostname: myhost'
// const RESOURCE_INFO = 'If not specified, all available resources on the node will be used.'
const REPLICA_INFO = 'If a node is specified, the replica cannot be modified.'

const advancedOpen = ref(false)

const persistentStoragePaths = ref('')

// Prevent directly overwriting store data
const pendingWorkspaceId = ref<string>('')
// Advanced options (keep data synced)
const targetWorkspaceId = computed<string>({
  get: () => pendingWorkspaceId.value || store.currentWorkspaceId || store.firstWorkspace || '',
  set: (val: string) => {
    pendingWorkspaceId.value = val
  },
})

const copyImage = async () => {
  if (!form.image) return
  await copyText(form.image)
}

const showAdvanced = ref(false)
const fetchWorkspaceOption = () => store.fetchWorkspace(true)

const curPriority = computed(() => (isManager.value || store.isCurrentWorkspaceAdmin() ? 2 : 1))

type EntrypointMode = 'script' | 'custom'
const entrypointModeOptions = [
  { label: '简单模式', value: 'script' },
  { label: '自定义模式', value: 'custom' },
]

const initialForm = () => ({
  displayName: '',
  groupVersionKind: {
    kind: 'PyTorchJob',
    version: 'v1',
  },
  description: '',
  entrypointMode: 'script' as EntrypointMode,
  entryPoint: '',
  scriptPath: '',
  logRoot: '',
  isSupervised: false,
  image: '',
  maxRetry: 5,
  priority: unref(curPriority),
  resource: {
    replica: undefined as number | undefined,
    cpu: '',
    gpu: '',
    memory: '',
    ephemeralStorage: '',
  },
  envList: [
    {
      key: '',
      value: '',
    },
  ],
  labelList: [
    {
      key: '',
      value: '',
    },
  ],

  resourceType: 'replicas',
  nodeList: [] as string[],
  dependencies: [],
  excludedNodes: [] as string[],

  timeout: undefined,
  schedulerTime: '',

  secretIds: [] as string[],
  preheat: false,
  nodesAffinity: '' as '' | 'required' | 'preferred',
  forceHostNetwork: false,
  rdmaMode: 'Selected' as 'Selected' | 'Disabled',
  rdmaResourceNames: [] as string[],
  tensorBoardEnabled: false,
  tensorBoardLogDir: '',
  notificationEnabled: false,
  notificationWebhookUrl: '',
  notificationIntervalMinutes: 20,
})
const form = reactive({ ...initialForm() })
const isRetry = ref(false) // isAutoRetry

const buildScriptEntrypoint = (scriptPath: string, logRoot: string) => {
  const quote = (value: string) => `'${value.replace(/'/g, `'"'"'`)}'`
  const wrapper = `set -euo pipefail
SCRIPT_PATH="$1"
LOG_ROOT="$2"

source /opt/dtk/env.sh
: "\${NNODES:?SaFE did not inject NNODES}"
: "\${NODE_RANK:?SaFE did not inject NODE_RANK}"
: "\${MASTER_ADDR:?SaFE did not inject MASTER_ADDR}"
: "\${MASTER_PORT:?SaFE did not inject MASTER_PORT}"
: "\${GPUS_PER_NODE:?SaFE did not inject GPUS_PER_NODE}"
: "\${POD_NAME:?SaFE did not inject POD_NAME}"
export NPROC_PER_NODE="\${GPUS_PER_NODE}"
DISPATCH_COUNT="\${DISPATCH_COUNT:-1}"
case "\${DISPATCH_COUNT}" in
  ''|*[!0-9]*|0) DISPATCH_COUNT=1 ;;
esac

run_training() {
  exec bash -- "\${SCRIPT_PATH}"
}

if [ -z "\${LOG_ROOT}" ]; then
  run_training
fi

TRAINING_NAME="\${POD_NAME%-master-*}"
if [ "\${TRAINING_NAME}" = "\${POD_NAME}" ]; then
  TRAINING_NAME="\${POD_NAME%-worker-*}"
fi
if [ "\${TRAINING_NAME}" = "\${POD_NAME}" ]; then
  TRAINING_NAME="\${POD_NAME}"
fi

DISPATCH_DIR="dispatch-\${DISPATCH_COUNT}"
LOG_DIR="\${LOG_ROOT%/}/\${TRAINING_NAME}/\${DISPATCH_DIR}"
if ! mkdir -p -- "\${LOG_DIR}" 2>/dev/null; then
  printf 'SaFE: log directory %s is not writable; continuing without file logging\\n' "\${LOG_DIR}" >&2
  run_training
fi
LOG_FILE="\${LOG_DIR}/\${POD_NAME}.log"
if ! : > "\${LOG_FILE}" 2>/dev/null; then
  printf 'SaFE: log file %s is not writable; continuing without file logging\\n' "\${LOG_FILE}" >&2
  run_training
fi
if ! command -v tee >/dev/null 2>&1; then
  printf 'SaFE: tee is unavailable; continuing without file logging\\n' >&2
  run_training
fi
exec > >(tee -- "\${LOG_FILE}") 2>&1
exec bash -- "\${SCRIPT_PATH}"
`
  return `exec bash -s -- ${quote(scriptPath)} ${quote(logRoot)} <<'PRIMUS_SAFE_TRAINING_WRAPPER'\n${wrapper}PRIMUS_SAFE_TRAINING_WRAPPER\n`
}

const clonedLastNodes = ref<string[]>([])
watch(
  () => form.nodesAffinity,
  (newVal, oldVal) => {
    if (!clonedLastNodes.value.length) return
    if (newVal && !oldVal) {
      form.resourceType = 'nodes'
      form.nodeList = [...clonedLastNodes.value]
    } else if (!newVal && oldVal) {
      form.resourceType = 'replicas'
      form.nodeList = []
    }
  },
)
watch(
  () => form.resourceType,
  (newType) => {
    if (newType === 'nodes' && !form.nodesAffinity) {
      form.nodesAffinity = 'required'
    }
  },
)

// If today is selected, auto-fill current time
const midnightDefault = ref(new Date(2000, 0, 1, 0, 0, 0))
watch(
  () => form.schedulerTime,
  (val) => {
    if (!val) return

    const picked = dayjs(val, 'YYYY-MM-DD HH:mm')
    const now = dayjs(formatDisplayTime(Date.now()))
    const sameDay =
      picked.year() === now.year() && picked.month() === now.month() && picked.date() === now.date()
    const isMidnight = picked.hour() === 0 && picked.minute() === 0

    // If today + still at 00:00, auto-fill with current time
    if (sameDay && isMidnight) {
      form.schedulerTime = formatDisplayTime(Date.now(), 'YYYY-MM-DD HH:mm')
    }
  },
)

const { disabledDate, disabledHours, disabledMinutes, disabledSeconds } = useDatetimeLimit(
  toRef(form, 'schedulerTime'),
  1,
)

const flavorMaxVal = ref()
const placeholders = computed(() => {
  const val = flavorMaxVal.value ?? {}
  return {
    cpu: `1 to ${Math.min(val.cpu ?? 102, 102)}`,
    gpu: `0 to ${val['hygon.com/hcu'] ?? '-'}`,
    memory: `1 to ${Math.min(Number(byte2Gi(val.memory, undefined, false)) ?? 2000, 2000)}`,
    ephemeralStorage: `1 to ${Math.min(Number(byte2Gi(val['ephemeral-storage'], undefined, false)) ?? 6000, 6000)}`,
    replica: `Replica count`,
  }
})

const nameRegex = /^[a-z](?:[-a-z0-9]{0,42}[a-z0-9])?$/

const ruleFormRef = ref<FormInstance>()
const rules = reactive<FormRules>({
  hostname: [
    { required: true, message: 'Please input activity name', trigger: 'blur' },
    { max: 64, message: 'Must be less than 64 characters', trigger: 'blur' },
  ],

  displayName: [
    { required: true, message: 'Please input name', trigger: 'blur' },
    {
      pattern: nameRegex,
      message: 'Must start with lowercase letter, only a-z, 0-9, and "-" allowed, max 45 chars',
      trigger: 'blur',
    },
  ],
  entryPoint: [
    {
      validator: (_rule, value, callback) => {
        if (form.entrypointMode !== 'custom') return callback()
        if (!String(value ?? '').trim()) return callback(new Error('请输入启动命令'))
        callback()
      },
      trigger: 'blur',
    },
  ],
  scriptPath: [
    {
      validator: (_rule, value, callback) => {
        if (form.entrypointMode !== 'script') return callback()
        const path = String(value ?? '').trim()
        if (!path) return callback(new Error('请输入训练脚本的绝对路径'))
        if (!path.startsWith('/') || path.includes('\0')) {
          return callback(new Error('训练脚本路径必须是绝对路径'))
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  logRoot: [
    {
      validator: (_rule, value, callback) => {
        if (form.entrypointMode !== 'script') return callback()
        const path = String(value ?? '').trim()
        if (path && (!path.startsWith('/') || path.includes('\0'))) {
          return callback(new Error('日志根目录必须是绝对路径'))
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  image: [{ required: true, message: 'Please input image', trigger: 'blur' }],
  tensorBoardLogDir: [
    {
      validator: (_rule, value, callback) => {
        if (!form.tensorBoardEnabled) return callback()
        if (!value) return callback(new Error('Please input TensorBoard log directory'))
        if (!value.startsWith('/') || value.includes('\0')) {
          return callback(new Error('TensorBoard log directory must be an absolute Unix path'))
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  notificationWebhookUrl: [
    {
      validator: (_rule, value, callback) => {
        if (!form.notificationEnabled) return callback()
        if (!String(value ?? '').trim()) return callback(new Error('请输入 Webhook 地址'))
        try {
          const parsed = new URL(String(value).trim())
          if (!['http:', 'https:'].includes(parsed.protocol) || !parsed.hostname) {
            return callback(new Error('请输入有效的 HTTP(S) Webhook 地址'))
          }
        } catch {
          return callback(new Error('请输入有效的 Webhook 地址'))
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  'resource.replica': [{ required: true, message: 'Please input replica', trigger: 'blur' }],
  'resource.cpu': [{ required: true, message: 'Please input cpu', trigger: 'blur' }],
  'resource.memory': [{ required: true, message: 'Please input memory', trigger: 'blur' }],
  'resource.ephemeralStorage': [
    { required: true, message: 'Please input ephemeral storage', trigger: 'blur' },
  ],
  nodeList: [
    {
      type: 'array',
      required: true,
      message: 'Please select at least one node',
      trigger: 'change',
    },
  ],
})

const submitting = ref(false)
const notificationAvailable = ref(false)
const notificationCapabilityMessage = ref('正在检查通知插件')
const notificationTesting = ref(false)

const loadNotificationCapabilities = async () => {
  try {
    const capability = await getTrainingNotificationCapabilities()
    notificationAvailable.value = capability.available
    notificationCapabilityMessage.value = capability.message || '通知插件尚未安装'
    if (!capability.available) form.notificationEnabled = false
  } catch {
    notificationAvailable.value = false
    notificationCapabilityMessage.value = '无法获取通知插件状态'
    form.notificationEnabled = false
  }
}

const testNotification = async () => {
  if (!form.notificationWebhookUrl.trim() || notificationTesting.value) return
  notificationTesting.value = true
  try {
    const started = await createTrainingNotificationTest({
      enabled: true,
      type: 'webhook',
      webhookUrl: form.notificationWebhookUrl.trim(),
      intervalMinutes: form.notificationIntervalMinutes,
    })
    for (let index = 0; index < 8; index++) {
      await new Promise((resolve) => setTimeout(resolve, 1000))
      const result = await getTrainingNotificationTest(started.testId)
      if (result.phase === 'Succeeded') {
        ElMessage.success(localizeUiText("测试成功"))
        return
      }
      if (result.phase === 'Failed') throw new Error(result.message || '测试发送失败')
    }
    ElMessage.info(localizeUiText("测试请求已提交，可继续创建训练任务"))
  } catch (error: any) {
    ElMessage.error(error?.message || localizeUiText("测试发送失败；不影响训练任务创建"))
  } finally {
    notificationTesting.value = false
  }
}

const onSubmit = async (formEl: FormInstance | undefined) => {
  if (!formEl) return
  if (!store.currentWorkspaceId) return
  if (submitting.value) return
  try {
    await formEl.validate()
    submitting.value = true

    if (!isEdit.value && form.rdmaMode === 'Selected') {
      fetchRdmaOptions.cancel()
      await loadRdmaOptions()
    }

    if (props.action === 'Clone' && form.schedulerTime) {
      const picked = dayjs(form.schedulerTime, 'YYYY-MM-DD HH:mm')
      const now = dayjs(formatDisplayTime(Date.now()))

      if (picked.isBefore(now)) {
        ElMessage.warning(localizeUiText("Selected schedule time is in the past. Please choose a future time."))
        return
      }
    }

    // Build secrets array
    const secrets = form.secretIds.map((id) => ({ id }))

    const {
      envList,
      labelList,
      resourceType,
      nodeList,
      resource,
      entrypointMode,
      entryPoint,
      scriptPath,
      logRoot,
      schedulerTime,
      timeout,
      secretIds,
      excludedNodes,
      nodesAffinity: _nodesAffinity,
      rdmaMode: _rdmaMode,
      rdmaResourceNames: _rdmaResourceNames,
      tensorBoardEnabled: _tensorBoardEnabled,
      tensorBoardLogDir: _tensorBoardLogDir,
      notificationEnabled: _notificationEnabled,
      notificationWebhookUrl: _notificationWebhookUrl,
      notificationIntervalMinutes: _notificationIntervalMinutes,
      ...addPayload
    } = form

    if (!flavorMaxVal.value?.['hygon.com/hcu']) form.resource.gpu = ''

    const baseResource = {
      cpu: form.resource.cpu,
      gpu: Number(form.resource.gpu) === 0 ? '' : (form.resource.gpu ?? ''),
      memory: `${form.resource.memory}Gi`,
      ephemeralStorage: `${form.resource.ephemeralStorage}Gi`,
    }

    // Build resources array - PyTorch jobs require special split logic
    const buildResources = () => {
      const totalReplica = resourceType === 'replicas' ? form.resource.replica : nodeList.length

      if (totalReplica && totalReplica > 1) {
        // Split into two resources: [1, totalReplica - 1]
        return [
          { ...baseResource, replica: 1 },
          { ...baseResource, replica: totalReplica - 1 },
        ]
      } else {
        // Single resource
        return [{ ...baseResource, replica: totalReplica || 1 }]
      }
    }

    const resources = buildResources()
    if (form.rdmaMode === 'Selected' && !form.rdmaResourceNames.length) {
      ElMessage.error(localizeUiText("未选择共同可用的 IB/SHCA 资源。请选择“仅使用 TCP”，或至少选择一个 IB 资源。"))
      return
    }
    const rdma =
      form.rdmaMode === 'Disabled'
        ? { schemaVersion: 'v1' as const, mode: 'Disabled' as const, resourceNames: [] }
        : {
            schemaVersion: 'v1' as const,
            mode: 'Selected' as const,
            resourceNames: [...form.rdmaResourceNames].sort(),
          }
    const nodeListPayload = resourceType !== 'replicas' ? { specifiedNodes: nodeList } : {}
    // excludedNodes only works in replica mode, mutually exclusive with specifiedNodes
    const excludedNodesPayload =
      resourceType === 'replicas'
        ? (() => {
            const arr = (excludedNodes ?? []).filter(Boolean)
            return arr.length ? arr : undefined
          })()
        : undefined

    if (!isEdit.value) {
      await addWorkload({
        ...addPayload,
        ...nodeListPayload,
        resources,
        rdma,
        tensorBoard: form.tensorBoardEnabled
          ? { enabled: true, logDir: form.tensorBoardLogDir.trim() }
          : { enabled: false },
        notification: form.notificationEnabled
          ? {
              enabled: true,
              type: 'webhook',
              webhookUrl: form.notificationWebhookUrl.trim(),
              intervalMinutes: form.notificationIntervalMinutes,
            }
          : { enabled: false },
        workspace: props.action === 'Clone' ? pendingWorkspaceId.value : store.currentWorkspaceId!,
        env: convertListToKeyValueMap(envList),
        customerLabels: convertListToKeyValueMap(labelList),
        maxRetry: isRetry.value ? form.maxRetry : 0,
        ...(entrypointMode === 'script'
          ? {
              entryPoints: Array.from({ length: resources.length }, () =>
                encodeToBase64String(buildScriptEntrypoint(scriptPath.trim(), logRoot.trim())),
              ),
            }
          : {
              entryPoints: Array.from({ length: resources.length }, () =>
                encodeToBase64String(entryPoint),
              ),
            }),
        images: Array.from({ length: resources.length }, () => form.image),
        ...(form.schedulerTime
          ? { cronJobs: [{ schedule: toUTCISOString(form.schedulerTime), action: 'start' }] }
          : {}),
        ...(form.timeout ? { timeout: form.timeout } : {}),
        ...(secrets.length > 0 ? { secrets: secrets } : {}),
        ...(excludedNodesPayload ? { excludedNodes: excludedNodesPayload } : {}),
        ...(form.nodesAffinity
          ? { nodesAffinity: form.nodesAffinity as 'required' | 'preferred' }
          : {}),
        ...(cachedUseWorkspaceStorage.value !== undefined
          ? { useWorkspaceStorage: cachedUseWorkspaceStorage.value }
          : {}),
      })
      ElMessage({ message: localizeUiText("Create successful"), type: 'success' })
    } else {
      if (!props.wlid) return

      if (isLimited.value) {
        await editWorkload(props.wlid, {
          description: form.description,
          ...(form.timeout !== undefined ? { timeout: form.timeout } : {}),
        })
      } else {
        await editWorkload(props.wlid, {
          description: form.description,
          priority: form.priority,
          resources,
          env: convertListToKeyValueMap(form.envList),
          maxRetry: isRetry.value ? form.maxRetry : 0,
          ...(entrypointMode === 'script'
            ? {
                entryPoints: Array.from({ length: resources.length }, () =>
                  encodeToBase64String(buildScriptEntrypoint(form.scriptPath.trim(), form.logRoot.trim())),
                ),
              }
            : {
                entryPoints: Array.from({ length: resources.length }, () =>
                  encodeToBase64String(form.entryPoint),
                ),
              }),
          images: Array.from({ length: resources.length }, () => form.image),
          ...(form.schedulerTime
            ? { cronJobs: [{ schedule: form.schedulerTime, action: 'start' }] }
            : {}),
          ...(form.timeout !== undefined ? { timeout: form.timeout } : {}),
        })
      }
      ElMessage({ message: localizeUiText("Edit successful"), type: 'success' })
    }

    if (props.action === 'Clone' && pendingWorkspaceId.value !== store.currentWorkspaceId) {
      store.setCurrentWorkspace(pendingWorkspaceId.value)
      await store.fetchWorkspace(true)
    }

    emit('update:visible', false)
    emit('success')
  } catch (err) {
    if (err && typeof err === 'object' && !(err instanceof Error)) {
      const fields = err as Record<string, Array<{ message?: string }>>
      const firstKey = Object.keys(fields)[0]
      const firstMsg = fields[firstKey]?.[0]?.message || 'Invalid form'
      formEl.scrollToField?.(firstKey as any)
      ElMessage.error(firstMsg)
    }
  } finally {
    submitting.value = false
  }
}

const cancelAdd = () => {
  ElMessageBox.confirm(localizeUiText("All fields will be cleared."), localizeUiText("Clear form & close?"), {
    confirmButtonText: localizeUiText("OK"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  }).then(async () => {
    emit('update:visible', false)
    Object.assign(form, initialForm())
  })
}

function createBetweenRule(min: number, max: number, unit?: string): FormItemRule {
  return {
    validator: (_rule: unknown, value: unknown, callback: (err?: Error) => void) => {
      const num = Number(value)
      if (isNaN(num) || num < min || num > max) {
        callback(new Error(`Must be between ${min} and ${max}${unit ? ` ${unit}` : ''}`))
      } else {
        callback()
      }
    },
    trigger: 'blur',
  }
}
const fetchFlavorAvail = async () => {
  const flavorId = store.currentNodeFlavor
  if (!flavorId) return
  const res = await getNodeFlavorAvail(flavorId)
  flavorMaxVal.value = res
  rules['resource.cpu'] = [
    { required: true, message: 'Please input cpu', trigger: 'blur' },
    createBetweenRule(1, res.cpu),
  ]
  rules['resource.memory'] = [
    { required: true, message: 'Please input memory', trigger: 'blur' },
    createBetweenRule(1, Number(byte2Gi(res.memory ?? 0, 0, false))),
  ]
  rules['resource.ephemeralStorage'] = [
    { required: true, message: 'Please input ephemeral storage', trigger: 'blur' },
    createBetweenRule(1, Number(byte2Gi(res['ephemeral-storage'] ?? 0, 0, false))),
  ]
}

const setInitialFormValues = async () => {
  if (!props.wlid) return

  const res = await getWorkloadDetail(props.wlid)
  cachedUseWorkspaceStorage.value = res.useWorkspaceStorage

  isRetry.value = true

  form.displayName = res.displayName
  form.description = res.description
  // Existing workloads retain their raw entrypoint and open in custom mode.
  form.entrypointMode = 'custom'
  form.scriptPath = ''
  form.logRoot = ''
  // workload now supports entryPoints/images arrays; UI keeps a single entryPoint/image
  form.entryPoint =
    (Array.isArray(res.entryPoints) ? res.entryPoints[0] : undefined) ?? res.entryPoint ?? ''
  form.isSupervised = res.isSupervised ?? false
  form.image = (Array.isArray(res.images) ? res.images[0] : undefined) ?? res.image ?? ''
  form.maxRetry = res.maxRetry ?? 0
  form.timeout = res.timeout
  form.schedulerTime = decodeScheduleFromApi(res.cronJobs?.[0]?.schedule) ?? ''
  form.dependencies = res.dependencies ?? []

  // Regular users cannot select high priority; auto-downgrade to medium when cloning
  form.priority =
    isManager.value || store.isCurrentWorkspaceAdmin()
      ? res.priority
      : res.priority === 2
        ? 1
        : res.priority

  if (!isEdit.value && res.specifiedNodes?.length) {
    form.resourceType = 'nodes'
    form.nodeList = res.specifiedNodes
    form.nodesAffinity = res.nodesAffinity || 'required'
    clonedLastNodes.value = []
  } else {
    form.resourceType = 'replicas'
    form.nodesAffinity = ''
    const lastNodes = res.nodes?.length ? (res.nodes[res.nodes.length - 1] ?? []) : []
    clonedLastNodes.value = lastNodes
  }

  // resources changed to array; PyTorch jobs sum replica from index 0 and 1, other fields from index 0
  const firstResource = res.resources?.[0] || res.resource || {}
  const secondResource = res.resources?.[1] || {}
  const { gpuName, rdmaResource, ...clearResource } = firstResource
  form.resource = clearResource
  // replica needs to sum index 0 and index 1
  form.resource.replica = Number(firstResource.replica || 0) + Number(secondResource.replica || 0)
  form.resource.memory = firstResource?.memory?.replace(/Gi$/i, '') ?? ''
  form.resource.ephemeralStorage = firstResource?.ephemeralStorage?.replace(/Gi$/i, '') ?? ''

  form.envList = convertKeyValueMapToList(res.env)
  form.labelList = convertKeyValueMapToList(res.customerLabels)

  // Handle excludedNodes
  form.excludedNodes = res.excludedNodes ?? []

  // Handle secrets — clear when cloning, keep when editing
  if (props.action === 'Edit' && res.secrets && res.secrets.length > 0) {
    form.secretIds = res.secrets.map((s: any) => s.id)
  } else if (props.action === 'Clone') {
    form.secretIds = [] // Clear secrets when cloning so user can re-select
  }

  form.forceHostNetwork = res.forceHostNetwork ?? false
  form.rdmaMode = res.rdma?.mode === 'Disabled' ? 'Disabled' : 'Selected'
  form.rdmaResourceNames = Array.isArray(res.rdma?.resourceNames) ? [...res.rdma.resourceNames] : []
  form.tensorBoardEnabled = Boolean(res.tensorBoard?.enabled)
  form.tensorBoardLogDir = res.tensorBoard?.logDir ?? ''
  const sourceNotification = props.action === 'Clone'
    ? await getTrainingNotification(props.wlid).catch(() => res.notification)
    : res.notification
  form.notificationEnabled = Boolean(notificationAvailable.value && sourceNotification?.enabled)
  form.notificationWebhookUrl = sourceNotification?.webhookUrl ?? ''
  form.notificationIntervalMinutes = sourceNotification?.intervalMinutes ?? 20

  if (props.action === 'Clone') {
    fetchWorkspaceOption()
  }
  await nextTick()
  ruleFormRef.value?.clearValidate()
}

const fetchNodes = async () => {
  const nodes = await getNodesList({
    workspaceId: store.currentWorkspaceId,
    limit: -1,
    brief: true,
  }).catch(() => ({ items: [] }))
  nodeOptions.value = (nodes?.items ?? []).map((n: any) => ({
    label: n.hostname ?? n.nodeName ?? n.nodeId ?? n.name,
    value: n.nodeId ?? n.name ?? n.hostname,
    available: Boolean(n.available),
  }))
  // Also populate excludedNodeOptions with the same data
  excludedNodeOptions.value = (nodes?.items ?? []).map((n: any) => ({
    nodeId: n.nodeId ?? n.name ?? n.hostname,
    available: Boolean(n.available),
    internalIP: n.internalIP,
  }))
}

const fetchNodesOnDropdown = async () => {
  if (nodesLoading.value) return
  nodesLoading.value = true
  try {
    await fetchNodes()
  } finally {
    nodesLoading.value = false
  }
}

let rdmaRequestGeneration = 0
const loadRdmaOptions = async () => {
  const generation = ++rdmaRequestGeneration
  const workspace = props.action === 'Clone' ? pendingWorkspaceId.value : store.currentWorkspaceId
  if (!workspace || form.rdmaMode === 'Disabled' || isEdit.value) {
    rdmaLoading.value = false
    if (form.rdmaMode === 'Disabled') {
      rdmaOptions.value = []
      form.rdmaResourceNames = []
    }
    return
  }
  rdmaLoading.value = true
  try {
    const specifiedNodes = form.resourceType === 'nodes' ? form.nodeList.filter(Boolean) : undefined
    const excludedNodes =
      form.resourceType === 'replicas' ? form.excludedNodes.filter(Boolean) : undefined
    const response = await discoverRdmaResources({
      workspace,
      nodeFlavor: store.currentNodeFlavor || undefined,
      nodesAffinity: form.nodesAffinity || undefined,
      specifiedNodes,
      excludedNodes,
      customerLabels: convertListToKeyValueMap(form.labelList),
    })
    if (generation !== rdmaRequestGeneration) return
    rdmaOptions.value = response.resources ?? []
    const valid = new Set(rdmaOptions.value.map((item) => item.name))
    const retained = form.rdmaResourceNames.filter((name) => valid.has(name))
    form.rdmaResourceNames = retained.length ? retained : rdmaOptions.value.map((item) => item.name)
  } catch (error: any) {
    if (generation !== rdmaRequestGeneration) return
    rdmaOptions.value = []
    form.rdmaResourceNames = []
    ElMessage.warning(error?.message || localizeUiText("查询共同可用的 IB/SHCA 资源失败"))
  } finally {
    if (generation === rdmaRequestGeneration) rdmaLoading.value = false
  }
}
const fetchRdmaOptions = debounce(() => void loadRdmaOptions(), 300)

// Filter excluded nodes based on search query
const filteredExcludedNodeOptions = computed(() => {
  if (!excludedNodesSearchQuery.value) {
    return excludedNodeOptions.value
  }
  const query = excludedNodesSearchQuery.value.toLowerCase()
  return excludedNodeOptions.value.filter(
    (n) =>
      n.nodeId.toLowerCase().includes(query) ||
      (n.internalIP && n.internalIP.toLowerCase().includes(query)),
  )
})

// Custom filter method to capture search query
const filterExcludedNodes = (query: string) => {
  excludedNodesSearchQuery.value = query
}

const fetchImage = async (tag?: string) => {
  const res = await getImagesList({ flat: true, tag })
  imageOptions.value = res ?? []
}

// Use composable to handle nodes paste functionality
const { handleSelectVisibleChange: handleNodesVisibleChange } = useSelectPaste({
  options: nodeOptions,
  modelValue: toRef(form, 'nodeList'),
  successMessagePrefix: 'Matched and selected',
  warningMessagePrefix: 'Could not find nodes',
})

// Use composable to handle excludedNodes paste functionality
const { handleSelectVisibleChange: handleExcludedNodesVisibleChange } = useSelectPaste({
  options: computed(() =>
    excludedNodeOptions.value.map((n) => ({
      label: n.nodeId,
      value: n.nodeId,
    })),
  ),
  modelValue: toRef(form, 'excludedNodes'),
  successMessagePrefix: 'Matched and excluded',
  warningMessagePrefix: 'Could not find nodes',
})

const fetchWlOptions = async () => {
  const res = await getWorkloadsList({
    phase: 'Pending,Running',
    userId: userStore.userId,
    workspaceId: store.currentWorkspaceId,
  })
  wlOptions.value = res?.items?.map((v: any) => ({
    label: v.displayName,
    value: v.workloadId,
  }))
}
const filterImageOptions = debounce(async (query: string) => {
  if (!query) {
    await fetchImage()
  } else {
    await fetchImage(query)
  }
}, 300)

watch(
  () => store.currentWorkspaceId,
  (cur) => {
    if (!pendingWorkspaceId.value || pendingWorkspaceId.value === cur) {
      pendingWorkspaceId.value = cur ?? ''
    }
  },
  { immediate: true },
)

watch(
  () => [
    store.currentWorkspaceId,
    store.currentNodeFlavor,
    form.resourceType,
    form.nodesAffinity,
    form.nodeList.join(','),
    form.excludedNodes.join(','),
    JSON.stringify(form.labelList),
    form.rdmaMode,
  ],
  () => fetchRdmaOptions(),
)

const fetchPersistentStoragePaths = async () => {
  try {
    const wsId = store.currentWorkspaceId
    if (!wsId) return
    const res = await getWorkspaceDetail(wsId)
    const paths = (res.volumes ?? [])
      .map((v: { mountPath?: string }) => v.mountPath)
      .filter(Boolean)
    persistentStoragePaths.value = paths.length ? paths.join(', ') : ''
  } catch {
    persistentStoragePaths.value = ''
  }
}

const onOpen = async () => {
  showAdvanced.value = false
  await loadNotificationCapabilities()
  cachedUseWorkspaceStorage.value = undefined
  clonedLastNodes.value = []
  pendingWorkspaceId.value = store.currentWorkspaceId ?? store.firstWorkspace ?? ''
  fetchFlavorAvail()
  fetchImage()
  fetchWlOptions()
  fetchSecrets()
  fetchPersistentStoragePaths()
  if (props.action !== 'Create') {
    await setInitialFormValues()
  } else {
    ruleFormRef.value?.resetFields()
    Object.assign(form, initialForm())
  }
  fetchRdmaOptions.cancel()
  await loadRdmaOptions()
  await nextTick()
  if (props.action === 'Create') {
    setTimeout(() => ruleFormRef.value?.clearValidate(), 500)
  }
}
</script>
<style>
.el-drawer__header {
  padding: 12px 24px 4px;
  margin-bottom: 0;
}
.el-drawer__title {
  font-size: 18px;
  font-weight: 600;
}
.el-drawer__body {
  padding-bottom: 0;
}
</style>
<style scoped>
.drawer-body {
  overflow-y: auto;
  /* padding: 8px 24px 16px; */
}

/* Wrap each group in a card */
.section-card {
  background: var(--el-bg-color-overlay);
  border-radius: 10px;
  padding: 14px 16px 10px;
  margin-bottom: 20px; /* Add spacing between cards */

  /* Subtle border: barely visible stroke + shadow */
  border: 1px solid var(--el-border-color-lighter);
  box-shadow:
    0 2px 8px rgba(0, 0, 0, 0.08),
    0 1px 3px rgba(0, 0, 0, 0.04);
}

/* Use stronger shadow in dark mode */
html.dark .section-card {
  border: 1px solid rgba(255, 255, 255, 0.03);
  box-shadow:
    0 12px 35px rgba(0, 0, 0, 0.55),
    0 0 0 1px rgba(0, 0, 0, 0.7);
}

/* Slight lift on hover for card effect (optional) */
.section-card:hover {
  box-shadow:
    0 4px 12px rgba(0, 0, 0, 0.12),
    0 2px 6px rgba(0, 0, 0, 0.06);
  transform: translateY(-1px);
  transition: all 0.16s ease-out;
}

html.dark .section-card:hover {
  box-shadow:
    0 14px 40px rgba(0, 0, 0, 0.55),
    0 0 1px rgba(0, 0, 0, 0.9);
}

/* Section title */
.section-header {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 10px;
}
.section-header--clickable {
  cursor: pointer;
}
.section-bar {
  width: 4px;
  height: 18px;
  border-radius: 999px;
  margin-top: 2px;
  background-color: var(--safe-primary);
}
.section-title {
  font-size: var(--fs-subtitle);
  font-weight: 600;
  line-height: 1.2;
}
.section-subtitle {
  margin-top: 2px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.entrypoint-mode {
  width: 100%;
}

.entrypoint-notice {
  margin: -2px 0 16px 120px;
  padding: 10px 12px;
  border: 1px solid var(--el-color-info-light-5);
  border-radius: 6px;
  background: var(--el-color-info-light-9);
  color: var(--el-text-color-regular);
  font-size: 12px;
  line-height: 1.55;
  white-space: normal;
  overflow-wrap: anywhere;
}
.entrypoint-notice__title {
  margin-bottom: 4px;
  color: var(--el-color-info);
  font-weight: 600;
}
.entrypoint-notice__line + .entrypoint-notice__line {
  margin-top: 3px;
}
.entrypoint-field-help {
  display: block;
  width: 100%;
  margin-top: 6px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.55;
  white-space: normal;
  overflow-wrap: anywhere;
}
.inline-setting {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  min-height: 32px;
}
.inline-setting--wrap {
  align-items: center;
  flex-wrap: wrap;
}
.inline-setting__help {
  flex: 1 1 260px;
  min-width: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.55;
  white-space: normal;
  overflow-wrap: anywhere;
}

@media (max-width: 768px) {
  .entrypoint-notice {
    margin-left: 0;
  }
}

/* Advanced toggle arrow */
.section-chevron {
  transition: transform 0.18s ease-out;
  font-size: 16px;
  color: var(--el-text-color-secondary);
}
.section-chevron.is-open {
  transform: rotate(90deg);
}

/* Leave some space at the top of advanced expanded content */
.advanced-body {
  margin-top: 4px;
}

/* Slightly tighten top of collapsed area */
.advanced-collapse :deep(.el-collapse-item__header) {
  padding: 0;
}

/* Node select wrapper */
.node-select-wrapper {
  display: flex;
  align-items: center;
  width: 100%;
}
.node-select-wrapper .el-select {
  flex: 1;
}

/* Add some padding for labels/env section */
.kv-divider {
  margin: 4px 0 10px;
}
.kv-full {
  margin-bottom: 8px;
}
.kv-full :deep(.key-value-list-root) {
  width: 100%;
}

/* persistentStoragePath hint bar */
.persistent-storage-hint {
  display: flex;
  align-items: center;
  margin: 4px 4px 6px;
  padding: 6px 12px;
  font-size: 12px;
  line-height: 1.4;
  color: var(--el-text-color-secondary);
  background: var(--el-fill-color-light);
  border-left: 3px solid var(--el-border-color);
  border-radius: 4px;
}

/* Drawer footer */
.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding: 10px 24px;
  border-top: 1px solid var(--el-border-color-lighter);
}

/* Keep animation */
.fade-slide-enter-active,
.fade-slide-leave-active {
  transition: all 0.25s ease;
}
.fade-slide-enter-from,
.fade-slide-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
.rotate-180 {
  transform: rotate(180deg);
}
</style>
