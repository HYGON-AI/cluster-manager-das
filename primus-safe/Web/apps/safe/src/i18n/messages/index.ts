import { expressionMessages } from './expression'
import { manualMessages } from './manual'
import { nativeZhMessages } from './native_zh'
import { scriptMessages } from './script'
import { a2aMessages } from './a2a'
import { addonsMessages } from './addons'
import { addontempMessages } from './addontemp'
import { apikeysMessages } from './apikeys'
import { auditlogsMessages } from './auditlogs'
import { authoringMessages } from './authoring'
import { chatbotfullpageMessages } from './chatbotfullpage'
import { cicdMessages } from './cicd'
import { clustersMessages } from './clusters'
import { commonMessages } from './common'
import { datasetMessages } from './dataset'
import { deployMessages } from './deploy'
import { diagnoserMessages } from './diagnoser'
import { downloadMessages } from './download'
import { dynamoMessages } from './dynamo'
import { errorMessages } from './error'
import { evaluationMessages } from './evaluation'
import { faultMessages } from './fault'
import { feedbackmanagementMessages } from './feedbackmanagement'
import { homepageMessages } from './homepage'
import { imageregMessages } from './imagereg'
import { imagesMessages } from './images'
import { inferMessages } from './infer'
import { llmgatewayMessages } from './llmgateway'
import { loginMessages } from './login'
import { modeloptimizationMessages } from './modeloptimization'
import { modelsquareMessages } from './modelsquare'
import { monarchMessages } from './monarch'
import { nodeflavorMessages } from './nodeflavor'
import { nodesMessages } from './nodes'
import { playgroundagentMessages } from './playgroundagent'
import { pocochatpageMessages } from './pocochatpage'
import { posttrainMessages } from './posttrain'
import { preflightMessages } from './preflight'
import { publickeysMessages } from './publickeys'
import { qabaseMessages } from './qabase'
import { quickstartMessages } from './quickstart'
import { rayjobMessages } from './rayjob'
import { sandboxMessages } from './sandbox'
import { sandboxworkloadMessages } from './sandboxworkload'
import { secretsMessages } from './secrets'
import { settingsMessages } from './settings'
import { toolsMessages } from './tools'
import { torchftMessages } from './torchft'
import { trainingMessages } from './training'
import { usergroupMessages } from './usergroup'
import { usermanageMessages } from './usermanage'
import { videoplaygroundVueMessages } from './videoplayground_vue'
import { webshellMessages } from './webshell'
import { workloadMessages } from './workload'
import { workloadmanageMessages } from './workloadmanage'
import { workspaceMessages } from './workspace'

export const messages = {
  ...expressionMessages,
  ...manualMessages,
  ...nativeZhMessages,
  ...scriptMessages,
  ...a2aMessages,
  ...addonsMessages,
  ...addontempMessages,
  ...apikeysMessages,
  ...auditlogsMessages,
  ...authoringMessages,
  ...chatbotfullpageMessages,
  ...cicdMessages,
  ...clustersMessages,
  ...commonMessages,
  ...datasetMessages,
  ...deployMessages,
  ...diagnoserMessages,
  ...downloadMessages,
  ...dynamoMessages,
  ...errorMessages,
  ...evaluationMessages,
  ...faultMessages,
  ...feedbackmanagementMessages,
  ...homepageMessages,
  ...imageregMessages,
  ...imagesMessages,
  ...inferMessages,
  ...llmgatewayMessages,
  ...loginMessages,
  ...modeloptimizationMessages,
  ...modelsquareMessages,
  ...monarchMessages,
  ...nodeflavorMessages,
  ...nodesMessages,
  ...playgroundagentMessages,
  ...pocochatpageMessages,
  ...posttrainMessages,
  ...preflightMessages,
  ...publickeysMessages,
  ...qabaseMessages,
  ...quickstartMessages,
  ...rayjobMessages,
  ...sandboxMessages,
  ...sandboxworkloadMessages,
  ...secretsMessages,
  ...settingsMessages,
  ...toolsMessages,
  ...torchftMessages,
  ...trainingMessages,
  ...usergroupMessages,
  ...usermanageMessages,
  ...videoplaygroundVueMessages,
  ...webshellMessages,
  ...workloadMessages,
  ...workloadmanageMessages,
  ...workspaceMessages,
} as const

export type MessageKey = keyof typeof messages
