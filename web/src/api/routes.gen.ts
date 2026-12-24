// The routes of the control API, by operation ID. The source is the Go package
// internal/api: routes.go and the records in operations_*.go. To change a
// route, change it there and run "go generate ./internal/api/...".
// A route that takes the admin token only is not here: a workbench has none.
import type {
  BenchListResponse,
  BenchReport,
  BenchReportRequest,
  BenchRun,
  Catalog,
  ChatRequest,
  ChatSettings,
  ChatSettingsRequest,
  ControlSettings,
  ControlSettingsRequest,
  Conversation,
  ConversationCreateRequest,
  ConversationList,
  ConversationSaveRequest,
  ConversationSummary,
  DaemonStopAnswer,
  DaemonStopRequest,
  DoctorFixApplyRequest,
  DoctorFixPreview,
  DoctorFixResult,
  DoctorReport,
  EngineDefaultRequest,
  EngineFolders,
  EngineFoldersRequest,
  EngineInstall,
  EngineInstallList,
  EngineInstallRequest,
  EngineInstallation,
  EngineReleases,
  EngineRepository,
  EngineRepositoryRequest,
  EnginesResponse,
  FitAnswer,
  FitListResponse,
  FitRequest,
  FleetPolicy,
  FleetResponse,
  GatewayKey,
  GatewayKeyCreateRequest,
  GatewayKeyCreated,
  GatewayKeyList,
  GatewaySettings,
  GatewaySettingsRequest,
  HubCard,
  HubDownload,
  HubDownloadCancelRequest,
  HubDownloadList,
  HubDownloadRequest,
  HubRepo,
  HubSearchResponse,
  Instance,
  InstanceLogResponse,
  IntegrationApplyRequest,
  IntegrationList,
  IntegrationPreview,
  IntegrationResult,
  IntegrationTestResult,
  LibraryNotes,
  LibraryStorage,
  LogoutRequest,
  MachineProfile,
  Meta,
  ModelDeletePreview,
  ModelDeleteRequest,
  ModelDeleteResult,
  ModelFacts,
  ModelFactsRequest,
  ModelFolders,
  ModelFoldersRequest,
  ModelSettingsRequest,
  ModelSettingsResponse,
  ModelsResponse,
  NotificationList,
  PasswordRequest,
  Ping,
  PrepJob,
  PrepJobList,
  PrepOverview,
  PrepPlan,
  PrepRequest,
  ProposalRequest,
  RecipeRequest,
  SessionRequest,
  SessionResponse,
  SetupRequest,
  SetupState,
  StartInstanceRequest,
  UpdateSettings,
  UpdateSettingsRequest,
  UsageHistoryResponse,
  UsageRequestsResponse,
  VitalsHistoryResponse,
  VitalsResponse,
} from "./types.gen";

/** A body whose named fields can be left out. */
type Omissible<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>;

/** What each route takes and answers. */
export interface Operations {
  /** Cancel the benchmark that measures. */
  benchCancel: { params: { id: string }; answer: BenchRun };
  /** Read one benchmark run. */
  benchGet: { params: { id: string }; answer: BenchRun };
  /** List the benchmark that measures, and the saved runs. */
  benchList: { answer: BenchListResponse };
  /** Write a device report of saved benchmark runs. */
  benchReport: { body: Omissible<BenchReportRequest, "runs">; answer: BenchReport };
  /** Start a benchmark of the loaded model. */
  benchStart: { answer: BenchRun };
  /** Read the model catalog. */
  catalog: { answer: Catalog };
  /** Read the fit of each catalog model that can be checked. */
  catalogFit: { answer: FitListResponse };
  /** Check the fit of one catalog model. */
  catalogModelFit: { params: { id: string }; answer: FitAnswer };
  /** Read one saved conversation with its messages. */
  chat: { params: { id: string }; answer: Conversation };
  /** Send a chat completion through the gateway. It can load the model first. */
  chatCompletions: { body: Omissible<ChatRequest, "model" | "stream">; stream: true };
  /** Save a new conversation. */
  chatCreate: { body: Omissible<ConversationCreateRequest, "model">; answer: ConversationSummary };
  /** Delete one saved conversation. */
  chatDelete: { params: { id: string }; answer: void };
  /** Save the title and the messages of a conversation. */
  chatSave: { params: { id: string }; body: Omissible<ConversationSaveRequest, "model">; answer: ConversationSummary };
  /** Read the keeping of conversations. */
  chatSettings: { answer: ChatSettings };
  /** Turn the keeping of conversations on or off. */
  chatSettingsPut: { body: Omissible<ChatSettingsRequest, "keep_history">; answer: ChatSettings };
  /** List the saved conversations, the newest change first. */
  chats: { answer: ConversationList };
  /** Delete every saved conversation. */
  chatsDelete: { answer: void };
  /** Read the workbench address. */
  controlSettings: { answer: ControlSettings };
  /** Save the workbench address for the next start. */
  controlSettingsPut: { body: ControlSettingsRequest; answer: ControlSettings };
  /** Stop the daemon. */
  daemonStop: { body?: DaemonStopRequest; answer: DaemonStopAnswer };
  /** Read the last report of the doctor. */
  doctor: { query?: { fresh?: boolean }; answer: DoctorReport };
  /** Apply a fix of the doctor to this machine. */
  doctorFixApply: { params: { id: string }; body: DoctorFixApplyRequest; answer: DoctorFixResult };
  /** Preview a fix of the doctor. */
  doctorFixPreview: { params: { id: string }; answer: DoctorFixPreview };
  /** Undo an applied fix of the doctor. */
  doctorFixUndo: { params: { id: string }; answer: DoctorFixResult };
  /** Check a copy of an engine again. */
  engineCheck: { params: { engine: string; id: string }; answer: EngineInstallation };
  /** Take a copy out of Spork. */
  engineCopyRemove: { params: { engine: string; id: string }; answer: void };
  /** Make a copy the default copy of its engine. */
  engineDefault: { params: { engine: string }; body: EngineDefaultRequest; answer: void };
  /** Read the engine folders. */
  engineFolders: { answer: EngineFolders };
  /** Save the engine folders. */
  engineFoldersPut: { body: Omissible<EngineFoldersRequest, "dirs">; answer: EngineFolders };
  /** Cancel a running install. */
  engineInstallCancel: { params: { engine: string; job: string }; answer: EngineInstall };
  /** Start an install of an engine release. */
  engineInstallStart: { params: { engine: string }; body: Omissible<EngineInstallRequest, "version" | "make_default">; answer: EngineInstall };
  /** List the installs of an engine since the daemon started. */
  engineInstalls: { params: { engine: string }; answer: EngineInstallList };
  /** List the releases of the channel of an engine. */
  engineReleases: { params: { engine: string }; query?: { refresh?: boolean }; answer: EngineReleases };
  /** Read the repository that an engine follows. */
  engineRepository: { params: { engine: string }; answer: EngineRepository };
  /** Save the repository that an engine follows. */
  engineRepositoryPut: { params: { engine: string }; body: Omissible<EngineRepositoryRequest, "repo" | "accept">; answer: EngineRepository };
  /** List the engines and their copies. */
  engines: { answer: EnginesResponse };
  /** Read the event stream. */
  events: { query?: { topics?: string }; stream: true };
  /** List the instances, newest first. */
  fleet: { answer: FleetResponse };
  /** Read when the fleet unloads a model by itself. */
  fleetPolicy: { answer: FleetPolicy };
  /** Save when the fleet unloads a model by itself. */
  fleetPolicyPut: { body: Omissible<FleetPolicy, "idle_unload_minutes" | "pinned">; answer: FleetPolicy };
  /** Make an API key for the gateway. */
  gatewayKeyCreate: { body: Omissible<GatewayKeyCreateRequest, "scope">; answer: GatewayKeyCreated };
  /** Revoke an API key of the gateway. */
  gatewayKeyRevoke: { params: { id: string }; answer: GatewayKey };
  /** List the API keys of the gateway, oldest first. */
  gatewayKeys: { answer: GatewayKeyList };
  /** Read the gateway settings. */
  gatewaySettings: { answer: GatewaySettings };
  /** Move the gateway to another address or port. */
  gatewaySettingsPut: { body: GatewaySettingsRequest; answer: GatewaySettings };
  /** Read the model card of a repo at a revision. */
  hubCard: { query: { repo: string; revision?: string }; answer: HubCard };
  /** Add a download of a choice of a repo. */
  hubDownloadAdd: { body: Omissible<HubDownloadRequest, "revision">; answer: HubDownload };
  /** Cancel a download. */
  hubDownloadCancel: { params: { id: string }; body?: Omissible<HubDownloadCancelRequest, "remove_files">; answer: HubDownload };
  /** Pause a download that runs or waits. */
  hubDownloadPause: { params: { id: string }; answer: HubDownload };
  /** Put a paused download back in the queue. */
  hubDownloadResume: { params: { id: string }; answer: HubDownload };
  /** Put a failed or cancelled download back in the queue. */
  hubDownloadRetry: { params: { id: string }; answer: HubDownload };
  /** List the downloads, in the order they were added. */
  hubDownloads: { answer: HubDownloadList };
  /** Read a repo of the Hub and its files, grouped into choices. */
  hubRepo: { query: { repo: string; revision?: string }; answer: HubRepo };
  /** Search the Hugging Face Hub for repos. */
  hubSearch: { query?: { q?: string; format?: string; task?: string; sort?: string }; answer: HubSearchResponse };
  /** Read the last lines of the engine log of an instance. */
  instanceLog: { params: { id: string }; query?: { lines?: number }; answer: InstanceLogResponse };
  /** Start an engine for a model. */
  instanceStart: { body: Omissible<StartInstanceRequest, "options">; answer: Instance };
  /** Stop an instance, or cancel its load while it is queued. */
  instanceStop: { params: { id: string }; query?: { while?: string }; answer: Instance };
  /** Write the change of the last preview to the settings file of a coding tool. */
  integrationApply: { params: { id: string }; body: IntegrationApplyRequest; answer: IntegrationResult };
  /** Preview the change to the settings file of a coding tool. */
  integrationPreview: { params: { id: string }; answer: IntegrationPreview };
  /** Send one short request through the gateway, as the coding tool would. */
  integrationTest: { params: { id: string }; answer: IntegrationTestResult };
  /** Undo the change to the settings file of a coding tool. */
  integrationUndo: { params: { id: string }; answer: IntegrationResult };
  /** List the coding tools that Spork can set up, with their state. */
  integrations: { answer: IntegrationList };
  /** List the items of the model folders that the model list leaves out. */
  libraryNotes: { answer: LibraryNotes };
  /** Read the space that the models of each folder take. */
  libraryStorage: { answer: LibraryStorage };
  /** End the session of the caller. */
  logout: { body?: Omissible<LogoutRequest, "all">; answer: void };
  /** Read the profile of this machine. */
  machine: { answer: MachineProfile };
  /** Describe the daemon: its version, its features and its addresses. */
  meta: { answer: Meta };
  /** Delete the files of a model. */
  modelDelete: { params: { id: string }; body: ModelDeleteRequest; answer: ModelDeleteResult };
  /** List the files that deleting a model removes. */
  modelDeletePreview: { params: { id: string }; answer: ModelDeletePreview };
  /** Read the facts of a model. */
  modelFacts: { params: { id: string }; answer: ModelFacts };
  /** Clear the facts that the owner set for a model. */
  modelFactsDelete: { params: { id: string }; answer: ModelFacts };
  /** Save the facts that the owner sets for a model. */
  modelFactsPut: { params: { id: string }; body: Omissible<ModelFactsRequest, "max_output_tokens" | "vision" | "reasoning" | "reasoning_levels">; answer: ModelFacts };
  /** Check the fit of a model with launch settings. */
  modelFit: { params: { id: string }; body?: Omissible<FitRequest, "options">; answer: FitAnswer };
  /** Read the model folders. */
  modelFolders: { answer: ModelFolders };
  /** Save the model folders. */
  modelFoldersPut: { body: Omissible<ModelFoldersRequest, "dir" | "extra_dirs">; answer: ModelFolders };
  /** Choose whether a start ignores the proposed launch settings. */
  modelProposalPut: { params: { id: string }; body: Omissible<ProposalRequest, "ignored">; answer: ModelSettingsResponse };
  /** Delete a recipe of a model. */
  modelRecipeDelete: { params: { id: string; name: string }; answer: ModelSettingsResponse };
  /** Save a recipe of a model under a name. */
  modelRecipePut: { params: { id: string; name: string }; body: RecipeRequest; answer: ModelSettingsResponse };
  /** Read the launch settings of a model. */
  modelSettings: { params: { id: string }; answer: ModelSettingsResponse };
  /** Clear the launch settings of a model. */
  modelSettingsDelete: { params: { id: string }; answer: ModelSettingsResponse };
  /** Save the launch settings of a model. */
  modelSettingsPut: { params: { id: string }; body: Omissible<ModelSettingsRequest, "options">; answer: ModelSettingsResponse };
  /** List the models of the library. */
  models: { answer: ModelsResponse };
  /** Read the fit of each model of the library. */
  modelsFit: { answer: FitListResponse };
  /** Dismiss one notification. */
  notificationDismiss: { params: { id: string }; answer: NotificationList };
  /** Mark one notification as read. */
  notificationRead: { params: { id: string }; answer: NotificationList };
  /** List the notifications, the newest first. */
  notifications: { answer: NotificationList };
  /** Dismiss every notification. */
  notificationsDismiss: { answer: NotificationList };
  /** Mark every notification as read. */
  notificationsRead: { answer: NotificationList };
  /** Clear the workbench password. */
  passwordClear: { answer: void };
  /** Set the workbench password. */
  passwordSet: { body: PasswordRequest; answer: void };
  /** Sign in with the workbench password. */
  passwordSignIn: { body: PasswordRequest; auth: false; answer: SessionResponse };
  /** Say that this is Spork. */
  ping: { query?: { challenge?: string; session?: string }; auth: false; answer: Ping };
  /** Read the state of the conversions. */
  prep: { answer: PrepOverview };
  /** Cancel the running conversion. */
  prepCancel: { params: { id: string }; answer: PrepJob };
  /** List the conversion jobs, the running one first. */
  prepJobs: { answer: PrepJobList };
  /** Plan a conversion without starting it. */
  prepPlan: { body: PrepRequest; answer: PrepPlan };
  /** Start a conversion of a model with a recipe. */
  prepStart: { body: PrepRequest; answer: PrepJob };
  /** Trade a login code for a session. */
  session: { body: SessionRequest; auth: false; answer: SessionResponse };
  /** Read the choices that the person made in setup. */
  setup: { answer: SetupState };
  /** Save the choices that the person made in setup. */
  setupPut: { body: Omissible<SetupRequest, "dismissed" | "finished" | "replied" | "skipped">; answer: SetupState };
  /** Read the daily check of the engine releases. */
  updateSettings: { answer: UpdateSettings };
  /** Turn the daily check of the engine releases on or off. */
  updateSettingsPut: { body: Omissible<UpdateSettingsRequest, "check">; answer: UpdateSettings };
  /** Clear the request log and the usage history. */
  usageClear: { answer: void };
  /** Read the hourly usage totals of a span. */
  usageHistory: { query?: { from?: string; to?: string }; answer: UsageHistoryResponse };
  /** Read the request log, newest first. */
  usageRequests: { answer: UsageRequestsResponse };
  /** Read the last sample of the vitals. */
  vitals: { answer: VitalsResponse };
  /** Read the samples of the last ten minutes. */
  vitalsHistory: { answer: VitalsHistoryResponse };
}

/** The method and the path under /api/v1 of each route. */
export const routes: Readonly<Record<keyof Operations, string>> = {
  benchCancel: "POST /bench/{id}/cancel",
  benchGet: "GET /bench/{id}",
  benchList: "GET /bench",
  benchReport: "POST /bench/report",
  benchStart: "POST /bench",
  catalog: "GET /catalog",
  catalogFit: "GET /catalog/fit",
  catalogModelFit: "GET /catalog/fit/{id}",
  chat: "GET /chats/{id}",
  chatCompletions: "POST /chat/completions",
  chatCreate: "POST /chats",
  chatDelete: "DELETE /chats/{id}",
  chatSave: "PUT /chats/{id}",
  chatSettings: "GET /settings/chat",
  chatSettingsPut: "PUT /settings/chat",
  chats: "GET /chats",
  chatsDelete: "DELETE /chats",
  controlSettings: "GET /settings/control",
  controlSettingsPut: "PUT /settings/control",
  daemonStop: "POST /daemon/stop",
  doctor: "GET /doctor",
  doctorFixApply: "POST /doctor/fixes/{id}/apply",
  doctorFixPreview: "POST /doctor/fixes/{id}/preview",
  doctorFixUndo: "POST /doctor/fixes/{id}/undo",
  engineCheck: "POST /engines/{engine}/installations/{id}/check",
  engineCopyRemove: "DELETE /engines/{engine}/installations/{id}",
  engineDefault: "POST /engines/{engine}/default",
  engineFolders: "GET /settings/engines",
  engineFoldersPut: "PUT /settings/engines",
  engineInstallCancel: "DELETE /engines/{engine}/installs/{job}",
  engineInstallStart: "POST /engines/{engine}/installs",
  engineInstalls: "GET /engines/{engine}/installs",
  engineReleases: "GET /engines/{engine}/releases",
  engineRepository: "GET /engines/{engine}/repository",
  engineRepositoryPut: "PUT /engines/{engine}/repository",
  engines: "GET /engines",
  events: "GET /events",
  fleet: "GET /fleet",
  fleetPolicy: "GET /fleet/policy",
  fleetPolicyPut: "PUT /fleet/policy",
  gatewayKeyCreate: "POST /gateway/keys",
  gatewayKeyRevoke: "DELETE /gateway/keys/{id}",
  gatewayKeys: "GET /gateway/keys",
  gatewaySettings: "GET /settings/gateway",
  gatewaySettingsPut: "PUT /settings/gateway",
  hubCard: "GET /hub/card",
  hubDownloadAdd: "POST /hub/downloads",
  hubDownloadCancel: "POST /hub/downloads/{id}/cancel",
  hubDownloadPause: "POST /hub/downloads/{id}/pause",
  hubDownloadResume: "POST /hub/downloads/{id}/resume",
  hubDownloadRetry: "POST /hub/downloads/{id}/retry",
  hubDownloads: "GET /hub/downloads",
  hubRepo: "GET /hub/repo",
  hubSearch: "GET /hub/search",
  instanceLog: "GET /fleet/instances/{id}/log",
  instanceStart: "POST /fleet/instances",
  instanceStop: "DELETE /fleet/instances/{id}",
  integrationApply: "POST /integrations/{id}/apply",
  integrationPreview: "POST /integrations/{id}/preview",
  integrationTest: "POST /integrations/{id}/test",
  integrationUndo: "POST /integrations/{id}/undo",
  integrations: "GET /integrations",
  libraryNotes: "GET /library/notes",
  libraryStorage: "GET /library/storage",
  logout: "POST /auth/logout",
  machine: "GET /machine",
  meta: "GET /meta",
  modelDelete: "POST /library/{id}/delete",
  modelDeletePreview: "POST /library/{id}/delete/preview",
  modelFacts: "GET /models/{id}/facts",
  modelFactsDelete: "DELETE /models/{id}/facts",
  modelFactsPut: "PUT /models/{id}/facts",
  modelFit: "POST /models/{id}/fit",
  modelFolders: "GET /settings/models",
  modelFoldersPut: "PUT /settings/models",
  modelProposalPut: "PUT /models/{id}/settings/proposal",
  modelRecipeDelete: "DELETE /models/{id}/recipes/{name}",
  modelRecipePut: "PUT /models/{id}/recipes/{name}",
  modelSettings: "GET /models/{id}/settings",
  modelSettingsDelete: "DELETE /models/{id}/settings",
  modelSettingsPut: "PUT /models/{id}/settings",
  models: "GET /models",
  modelsFit: "GET /models/fit",
  notificationDismiss: "DELETE /notifications/{id}",
  notificationRead: "POST /notifications/{id}/read",
  notifications: "GET /notifications",
  notificationsDismiss: "DELETE /notifications",
  notificationsRead: "POST /notifications/read",
  passwordClear: "DELETE /auth/password",
  passwordSet: "PUT /auth/password",
  passwordSignIn: "POST /auth/password",
  ping: "GET /ping",
  prep: "GET /prep",
  prepCancel: "POST /prep/jobs/{id}/cancel",
  prepJobs: "GET /prep/jobs",
  prepPlan: "POST /prep/plan",
  prepStart: "POST /prep/jobs",
  session: "POST /auth/session",
  setup: "GET /setup",
  setupPut: "PUT /setup",
  updateSettings: "GET /settings/updates",
  updateSettingsPut: "PUT /settings/updates",
  usageClear: "POST /usage/clear",
  usageHistory: "GET /usage/history",
  usageRequests: "GET /usage/requests",
  vitals: "GET /vitals",
  vitalsHistory: "GET /vitals/history",
};
