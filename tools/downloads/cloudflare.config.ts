export default {
  worker: {
    name: "wingsh-downloads",
    compatibilityDate: "2026-12-16",
    entrypoint: "./worker.mjs",
    workersDev: true,
    previewUrls: false,
    cache: { enabled: true },
    observability: {
      enabled: true,
      headSamplingRate: 0.01,
      logs: { enabled: true, invocationLogs: false },
      traces: { enabled: true, headSamplingRate: 0.01 },
    },
  },
};
