<template>
  <div class="px-4 md:px-6 py-6 max-w-5xl mx-auto">
    <div class="flex flex-wrap justify-between items-center gap-3 mb-6">
      <div class="flex items-center gap-3">
        <el-button icon="el-icon-back" circle @click="$router.push('/salev2')"></el-button>
        <div>
          <h1 class="text-2xl font-bold text-slate-800">Mức sử dụng dịch vụ</h1>
          <p class="text-slate-500 text-sm" v-if="report">
            Cập nhật {{ formatTime(cachedAt) }} · giới hạn free tra ngày {{ report.limits_verified_at }}
          </p>
        </div>
      </div>
      <el-button type="primary" icon="el-icon-refresh" size="small" :loading="loading" @click="fetch(true)">Làm mới</el-button>
    </div>

    <div v-if="error" class="bg-red-50 text-red-700 border border-red-100 rounded-xl p-4 mb-6">{{ error }}</div>

    <div v-if="report" :class="['rounded-xl p-4 mb-6 border font-semibold',
        report.alerts ? 'bg-amber-50 border-amber-200 text-amber-800' : 'bg-emerald-50 border-emerald-200 text-emerald-800']">
      <span v-if="!report.alerts">✅ Tất cả dịch vụ đang trong giới hạn free.</span>
      <span v-else>⚠️ {{ report.alerts }} mục cần chú ý: {{ report.summary }}</span>
    </div>

    <div v-loading="loading && !report" class="space-y-6">
      <div v-for="group in groups" :key="group.service" class="bg-white rounded-2xl shadow-sm border border-slate-100 p-5">
        <div class="flex items-center justify-between mb-4">
          <h3 class="text-lg font-black text-slate-900">{{ group.service }}</h3>
          <span :class="['text-xs font-bold px-2 py-1 rounded', badgeClass(group.worst)]">{{ statusLabel(group.worst) }}</span>
        </div>
        <div v-for="(c, i) in group.checks" :key="i" class="py-2 border-t border-slate-50 first:border-t-0">
          <div class="flex flex-wrap justify-between items-baseline gap-2">
            <span class="text-sm font-semibold text-slate-700">{{ c.metric.trim() }}</span>
            <span class="text-sm font-black" :class="textClass(c.status)">{{ valueText(c) }}</span>
          </div>
          <el-progress v-if="c.limit > 0" :percentage="Math.min(100, Math.round(c.used / c.limit * 100))"
                       :color="barColor(c.status)" :show-text="false" :stroke-width="8" class="mt-1"></el-progress>
          <p v-if="c.note" class="text-xs text-slate-400 mt-1 break-words">{{ c.note }}</p>
        </div>
      </div>
    </div>
  </div>
</template>

<script>
const RANK = { INFO: 0, OK: 1, WARN: 2, ERROR: 3, OVER: 4 };

export default {
  data() {
    return { report: null, cachedAt: null, loading: false, error: '' };
  },
  computed: {
    groups() {
      if (!this.report) return [];
      const map = {};
      const order = [];
      (this.report.checks || []).forEach(c => {
        if (!map[c.service]) { map[c.service] = { service: c.service, checks: [], worst: 'INFO' }; order.push(c.service); }
        const g = map[c.service];
        g.checks.push(c);
        if (RANK[c.status] > RANK[g.worst]) g.worst = c.status;
      });
      return order.map(s => map[s]);
    }
  },
  mounted() { this.fetch(false); },
  methods: {
    async fetch(refresh) {
      this.loading = true;
      this.error = '';
      try {
        const res = await axios.get('/salev2/api/service-usage', { params: refresh ? { refresh: 1 } : {} });
        this.report = res.data.report;
        this.cachedAt = res.data.cached_at;
      } catch (e) {
        this.error = 'Không tải được dữ liệu: ' + (e.response?.data?.error || e.message);
      } finally {
        this.loading = false;
      }
    },
    valueText(c) {
      const n = v => (Math.round(v * 100) / 100).toLocaleString('vi-VN');
      if (c.limit > 0) return `${n(c.used)} / ${n(c.limit)} ${c.unit} (${Math.round(c.used / c.limit * 100)}%)`;
      if (c.unit) return `${n(c.used)} ${c.unit}`;
      return '';
    },
    statusLabel(s) {
      return { OK: 'Trong giới hạn', WARN: 'Sắp vượt', OVER: 'Vượt free', ERROR: 'Lỗi', INFO: 'Thông tin' }[s] || s;
    },
    badgeClass(s) {
      return { OK: 'bg-emerald-50 text-emerald-700', WARN: 'bg-amber-50 text-amber-700', OVER: 'bg-red-50 text-red-700',
               ERROR: 'bg-red-50 text-red-700', INFO: 'bg-slate-100 text-slate-500' }[s];
    },
    textClass(s) {
      return { OK: 'text-emerald-600', WARN: 'text-amber-600', OVER: 'text-red-600', ERROR: 'text-red-600' }[s] || 'text-slate-500';
    },
    barColor(s) {
      return { OK: '#10b981', WARN: '#f59e0b', OVER: '#ef4444' }[s] || '#94a3b8';
    },
    formatTime(t) {
      return t ? new Date(t).toLocaleString('vi-VN') : '';
    }
  }
};
</script>
