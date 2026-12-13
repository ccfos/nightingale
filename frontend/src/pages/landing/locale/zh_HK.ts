const zh_HK = {
  onboarding: {
    dismiss: '不再顯示',
    title: '新手引導',
    subtitle: '跟著做完這幾步，幾分鐘把監控跑起來',
    progress: '已完成 {{done}}/{{total}}',
    hostTrack: '主機監控線',
    dataTrack: '數據接入線',
    aiTrack: '智能化',
    optional: '可選',
    steps: {
      machine: { title: '部署採集器，接入主機', desc: '在主機部署 Categraf，機器會自動出現在裝置列表' },
      collectVerified: { title: '配置採集並驗證數據', desc: '按元件生成 Categraf 配置，確認指標已上報' },
      hostDashboard: { title: '套用主機監控大盤', desc: '一鍵導入內置主機大盤，立刻看到機器數據' },
      hostAlert: { title: '啟用主機告警', desc: '一鍵導入內置主機告警規則並啟用' },
      testDelivered: { title: '發送測試告警', desc: '用模擬事件確認通知能真正送到你手上' },
      datasource: { title: '配置數據源', desc: '接入 Prometheus / VictoriaMetrics 等數據源' },
      dashboard: { title: '建立儀表盤', desc: '把關心的指標視覺化成大盤' },
      alert: { title: '配置告警規則', desc: '為關鍵指標設定第一條告警規則' },
      notification: { title: '配置通知', desc: '讓告警透過釘釘/郵件等媒介真正發出來' },
      llm: { title: '接入大模型', desc: '配置 LLM，解鎖 AI 助手與智能分析' },
    },
  },
};

export default zh_HK;
