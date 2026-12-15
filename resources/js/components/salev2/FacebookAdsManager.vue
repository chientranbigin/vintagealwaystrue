<template>
    <div class="p-4 md:p-6 max-w-7xl mx-auto space-y-6">
        <!-- Header -->
        <div class="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3 bg-white p-4 md:p-5 rounded-2xl border border-slate-200 shadow-sm">
            <div>
                <h1 class="text-xl md:text-2xl font-bold text-slate-800 flex items-center gap-2">
                    <i class="el-icon-data-analysis text-blue-600"></i>
                    <span>Quản Lý Quảng Cáo Facebook</span>
                </h1>
                <p class="text-xs md:text-sm text-slate-500 mt-1">
                    Theo dõi hiệu quả 7 ngày gần nhất, số dư tài khoản và lên chiến dịch trực tiếp từ bài viết Page.
                </p>
            </div>
            <div class="flex items-center gap-2">
                <el-button icon="el-icon-refresh" :loading="loading" @click="fetchOverview" size="medium">Làm mới</el-button>
                <el-button type="primary" icon="el-icon-plus" @click="openCreateDialog" size="medium">Tạo quảng cáo</el-button>
            </div>
        </div>

        <el-alert v-if="errorMsg" :title="errorMsg" type="error" show-icon :closable="true" @close="errorMsg = ''"></el-alert>

        <!-- Summary Cards -->
        <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4" v-loading="loading">
            <!-- Account Balance -->
            <div class="bg-gradient-to-br from-emerald-500 to-teal-600 text-white p-5 rounded-2xl shadow-sm">
                <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold uppercase tracking-wider text-emerald-100">Số dư còn lại</span>
                    <i class="el-icon-wallet text-xl text-emerald-100"></i>
                </div>
                <div class="text-2xl font-bold mt-2">{{ formatVND(account.remaining_balance) }}</div>
                <div class="text-xs text-emerald-100 mt-1 truncate" :title="account.display_balance">
                    {{ account.display_balance || ('TK: ' + (account.id || 'act_274001369887577')) }}
                </div>
            </div>

            <!-- 7-day Spend -->
            <div class="bg-white p-5 rounded-2xl border border-slate-200 shadow-sm">
                <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold uppercase tracking-wider text-slate-400">Đã chi ({{ periodLabel }})</span>
                    <i class="el-icon-coin text-xl text-blue-500"></i>
                </div>
                <div class="text-2xl font-bold text-slate-800 mt-2">{{ formatVND(summary.total_spend) }}</div>
                <div class="text-xs text-slate-500 mt-1">
                    Trên {{ summary.campaign_count || 0 }} chiến dịch
                </div>
            </div>

            <!-- Messages & Cost/Message -->
            <div class="bg-white p-5 rounded-2xl border border-slate-200 shadow-sm">
                <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold uppercase tracking-wider text-slate-400">Tin nhắn mới ({{ periodLabel }})</span>
                    <i class="el-icon-chat-dot-round text-xl text-indigo-500"></i>
                </div>
                <div class="text-2xl font-bold text-slate-800 mt-2">{{ formatNumber(summary.total_messages) }}</div>
                <div class="text-xs text-slate-500 mt-1">
                    TB: <span class="font-semibold text-slate-700">{{ summary.avg_cost_per_message > 0 ? formatVND(summary.avg_cost_per_message) + '/tin' : 'Chưa có' }}</span>
                </div>
            </div>

            <!-- Impressions, Clicks & CTR -->
            <div class="bg-white p-5 rounded-2xl border border-slate-200 shadow-sm">
                <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold uppercase tracking-wider text-slate-400">Hiển thị & CTR ({{ periodLabel }})</span>
                    <i class="el-icon-view text-xl text-amber-500"></i>
                </div>
                <div class="text-2xl font-bold text-slate-800 mt-2">{{ formatNumber(summary.total_impressions) }}</div>
                <div class="text-xs text-slate-500 mt-1">
                    {{ formatNumber(summary.total_clicks) }} nhấp · CTR <span class="font-semibold text-slate-700">{{ formatPct(summary.avg_ctr) }}</span>
                </div>
            </div>
        </div>

        <!-- Campaigns Table -->
        <div class="bg-white rounded-2xl border border-slate-200 shadow-sm overflow-hidden">
            <div class="px-5 py-4 border-b border-slate-100 flex flex-col lg:flex-row lg:items-center lg:justify-between gap-3">
                <div>
                    <h2 class="text-base font-bold text-slate-800">Danh sách chiến dịch ({{ filter === 'active' ? 'Đang chạy' : periodLabel }})</h2>
                    <p class="text-xs text-slate-500">Số liệu hiệu quả tính trong {{ periodLabel }} (Tin nhắn, Giá/tin, CTR, CPM, CPC).</p>
                </div>
                <div class="flex flex-wrap items-center gap-2">
                    <el-radio-group v-model="filter" size="small" @change="fetchOverview">
                        <el-radio-button label="active">Đang chạy</el-radio-button>
                        <el-radio-button label="7d">7 ngày gần nhất</el-radio-button>
                        <el-radio-button label="month">1 tháng gần nhất</el-radio-button>
                    </el-radio-group>
                    <el-input
                        v-model="searchQuery"
                        placeholder="Tìm tên chiến dịch..."
                        prefix-icon="el-icon-search"
                        size="small"
                        clearable
                        class="w-full sm:w-56"
                    ></el-input>
                </div>
            </div>

            <div class="overflow-x-auto">
                <el-table :data="filteredCampaigns" v-loading="loading" stripe style="width: 100%" empty-text="Không có chiến dịch nào trong 7 ngày gần nhất">
                    <el-table-column label="Chiến dịch" min-width="240">
                        <template slot-scope="{ row }">
                            <div class="font-semibold text-slate-800 text-sm leading-snug">{{ row.name }}</div>
                            <div class="text-[11px] text-slate-400 mt-0.5">
                                <span v-if="row.daily_budget > 0">NS: {{ formatVND(row.daily_budget) }}/ngày · </span>
                                ID: {{ row.id }}
                            </div>
                        </template>
                    </el-table-column>

                    <el-table-column label="Bắt đầu - Kết thúc" width="185">
                        <template slot-scope="{ row }">
                            <div class="text-xs text-slate-700">
                                <span class="text-slate-400">Từ:</span> {{ formatDate(row.start_time || row.created_time) }}
                            </div>
                            <div class="text-xs text-slate-700 mt-0.5">
                                <span class="text-slate-400">Đến:</span> {{ row.stop_time ? formatDate(row.stop_time) : 'Chạy liên tục' }}
                            </div>
                        </template>
                    </el-table-column>

                    <el-table-column label="Trạng thái" width="140" align="center">
                        <template slot-scope="{ row }">
                            <el-tag :type="statusTagType(row.effective_status)" size="small" effect="dark">
                                {{ statusLabel(row.effective_status) }}
                            </el-tag>
                        </template>
                    </el-table-column>

                    <el-table-column label="Đã chi" width="130" align="right" sortable prop="spend">
                        <template slot-scope="{ row }">
                            <span class="font-bold text-slate-800">{{ formatVND(row.spend) }}</span>
                        </template>
                    </el-table-column>

                    <el-table-column label="Tin nhắn & Giá/tin" width="165" align="right">
                        <template slot-scope="{ row }">
                            <div class="font-bold text-indigo-600">{{ formatNumber(row.messages_started) }} tin</div>
                            <div class="text-xs text-slate-500">
                                {{ row.cost_per_message > 0 ? formatVND(row.cost_per_message) + '/tin' : '—' }}
                            </div>
                        </template>
                    </el-table-column>

                    <el-table-column label="Hiển thị / Reach" width="150" align="right">
                        <template slot-scope="{ row }">
                            <div class="text-slate-800 font-medium">{{ formatNumber(row.impressions) }}</div>
                            <div class="text-xs text-slate-400">Reach: {{ formatNumber(row.reach) }}</div>
                        </template>
                    </el-table-column>

                    <el-table-column label="CTR / CPC / CPM" width="165" align="right">
                        <template slot-scope="{ row }">
                            <div class="text-slate-800 font-medium">CTR: {{ formatPct(row.ctr) }}</div>
                            <div class="text-xs text-slate-400">
                                CPC: {{ formatVND(row.cpc) }} · CPM: {{ formatVND(row.cpm) }}
                            </div>
                        </template>
                    </el-table-column>

                    <el-table-column label="Đánh giá" width="140" align="center">
                        <template slot-scope="{ row }">
                            <el-tag :type="efficiencyTagType(row.efficiency)" size="small" effect="plain">
                                {{ row.efficiency_label }}
                            </el-tag>
                        </template>
                    </el-table-column>

                    <el-table-column label="Thao tác" width="120" align="center" fixed="right">
                        <template slot-scope="{ row }">
                            <el-button
                                v-if="row.status === 'ACTIVE'"
                                size="mini"
                                type="warning"
                                plain
                                :loading="togglingId === row.id"
                                @click="toggleCampaignStatus(row, 'PAUSED')"
                            >Tạm dừng</el-button>
                            <el-button
                                v-else
                                size="mini"
                                type="success"
                                plain
                                :loading="togglingId === row.id"
                                @click="toggleCampaignStatus(row, 'ACTIVE')"
                            >Bật chạy</el-button>
                        </template>
                    </el-table-column>
                </el-table>
            </div>
        </div>

        <!-- Create Ad Wizard Dialog -->
        <el-dialog
            title="Tạo Quảng Cáo Từ Bài Viết Page"
            :visible.sync="createDialogVisible"
            width="92%"
            top="4vh"
            custom-class="max-w-4xl rounded-2xl"
        >
            <el-steps :active="createStep" finish-status="success" simple class="mb-5">
                <el-step title="1. Chọn bài viết"></el-step>
                <el-step title="2. Review cấu hình & Tạo"></el-step>
            </el-steps>

            <!-- Step 1: Select Post -->
            <div v-if="createStep === 0" class="space-y-4">
                <div class="flex items-center justify-between gap-2">
                    <el-input
                        v-model="postSearch"
                        placeholder="Tìm nội dung bài viết..."
                        prefix-icon="el-icon-search"
                        size="small"
                        clearable
                    ></el-input>
                    <el-button icon="el-icon-refresh" size="small" :loading="postsLoading" @click="fetchPosts">Tải lại</el-button>
                </div>

                <div v-loading="postsLoading" class="grid grid-cols-1 md:grid-cols-2 gap-3 max-h-[55vh] overflow-y-auto pr-1">
                    <div
                        v-for="post in filteredPosts"
                        :key="post.id"
                        @click="selectPost(post)"
                        :class="selectedPost && selectedPost.id === post.id ? 'border-blue-600 bg-blue-50/50 ring-2 ring-blue-200' : 'border-slate-200 hover:border-blue-300 bg-white'"
                        class="border rounded-xl p-3 flex gap-3 cursor-pointer transition-all"
                    >
                        <img
                            v-if="post.full_picture"
                            :src="post.full_picture"
                            class="w-20 h-20 object-cover rounded-lg flex-shrink-0 bg-slate-100"
                            alt=""
                        />
                        <div v-else class="w-20 h-20 rounded-lg bg-slate-100 flex items-center justify-center text-slate-400 flex-shrink-0">
                            <i class="el-icon-picture-outline text-2xl"></i>
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="text-[11px] text-slate-400">{{ formatDate(post.created_time) }}</div>
                            <p class="text-xs text-slate-700 mt-1 line-clamp-3 whitespace-pre-line">
                                {{ post.message || '(Bài viết không có nội dung chữ)' }}
                            </p>
                        </div>
                    </div>
                </div>
            </div>

            <!-- Step 2: Review Config -->
            <div v-if="createStep === 1" class="space-y-4">
                <!-- Selected Post Preview -->
                <div v-if="selectedPost" class="flex items-center gap-3 p-3 bg-slate-50 border border-slate-200 rounded-xl">
                    <img v-if="selectedPost.full_picture" :src="selectedPost.full_picture" class="w-14 h-14 object-cover rounded-lg flex-shrink-0" alt="" />
                    <div class="min-w-0 flex-1">
                        <div class="text-xs font-bold text-slate-700">Bài viết đã chọn</div>
                        <div class="text-xs text-slate-500 truncate">{{ selectedPost.message || selectedPost.id }}</div>
                    </div>
                    <el-button size="mini" @click="createStep = 0">Đổi bài</el-button>
                </div>

                <el-form :model="adForm" label-position="top" size="small">
                    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
                        <el-form-item label="Tên chiến dịch">
                            <el-input v-model="adForm.campaign_name" placeholder="Nhập tên chiến dịch..."></el-input>
                        </el-form-item>

                        <el-form-item label="Ngân sách hàng ngày (VND)">
                            <el-input-number v-model="adForm.daily_budget" :min="30000" :step="10000" class="w-full"></el-input-number>
                            <div class="flex gap-1.5 mt-1.5">
                                <el-button v-for="amt in [90000, 100000, 150000, 200000]" :key="amt" size="mini" @click="adForm.daily_budget = amt">
                                    {{ (amt / 1000) }}k
                                </el-button>
                            </div>
                        </el-form-item>

                        <el-form-item label="Thời gian chạy (Số ngày)">
                            <el-input-number v-model="adForm.duration_days" :min="0" :max="60" class="w-full"></el-input-number>
                            <div class="flex gap-1.5 mt-1.5">
                                <el-button size="mini" @click="adForm.duration_days = 4">4 ngày</el-button>
                                <el-button size="mini" @click="adForm.duration_days = 7">7 ngày</el-button>
                                <el-button size="mini" @click="adForm.duration_days = 0">Chạy liên tục</el-button>
                            </div>
                        </el-form-item>

                        <el-form-item label="Tệp đối tượng (Lookalike / Custom Audience)">
                            <el-select v-model="adForm.custom_audience_id" clearable placeholder="Không chọn (chạy rộng)" class="w-full">
                                <el-option
                                    v-for="aud in audiences"
                                    :key="aud.id"
                                    :label="aud.name"
                                    :value="aud.id"
                                ></el-option>
                            </el-select>
                        </el-form-item>

                        <el-form-item label="Giới tính & Độ tuổi">
                            <div class="flex items-center gap-2">
                                <el-select v-model="adForm.gender" class="w-32">
                                    <el-option label="Tất cả" value="all"></el-option>
                                    <el-option label="Nam" value="male"></el-option>
                                    <el-option label="Nữ" value="female"></el-option>
                                </el-select>
                                <el-input-number v-model="adForm.age_min" :min="18" :max="65" controls-position="right" class="w-24"></el-input-number>
                                <span class="text-slate-400">–</span>
                                <el-input-number v-model="adForm.age_max" :min="18" :max="65" controls-position="right" class="w-24"></el-input-number>
                            </div>
                        </el-form-item>

                        <el-form-item label="Chế độ Đối tượng Advantage+">
                            <el-switch v-model="adForm.advantage_audience" active-text="Bật (gợi ý Lookalike)" inactive-text="Tắt (thuần Lookalike)"></el-switch>
                        </el-form-item>

                        <el-form-item label="Trạng thái sau khi tạo">
                            <el-radio-group v-model="adForm.status">
                                <el-radio-button label="PAUSED">Tạm dừng (Kiểm tra lại)</el-radio-button>
                                <el-radio-button label="ACTIVE">Chạy ngay</el-radio-button>
                            </el-radio-group>
                        </el-form-item>
                    </div>
                </el-form>

                <!-- Review Summary -->
                <div class="bg-blue-50 border border-blue-200 rounded-xl p-3.5 text-xs text-blue-900 space-y-1">
                    <div class="font-bold">Tóm tắt cấu hình sẽ tạo:</div>
                    <div>• Mục tiêu: <b>Tăng tin nhắn (Messenger)</b> (Vị trí: Việt Nam)</div>
                    <div>• Ngân sách: <b>{{ formatVND(adForm.daily_budget) }}/ngày</b> · Thời gian: <b>{{ adForm.duration_days > 0 ? adForm.duration_days + ' ngày (tổng ~' + formatVND(adForm.daily_budget * adForm.duration_days) + ')' : 'Chạy liên tục' }}</b> · Trạng thái: <b>{{ adForm.status === 'ACTIVE' ? 'Chạy ngay' : 'Tạm dừng (PAUSED)' }}</b></div>
                    <div>• Đối tượng: <b>{{ selectedAudienceName }}</b> · Tuổi {{ adForm.age_min }}–{{ adForm.age_max }}</div>
                </div>
            </div>

            <span slot="footer" class="flex justify-between items-center">
                <el-button v-if="createStep === 1" @click="createStep = 0">Quay lại</el-button>
                <span v-else></span>
                <div class="flex gap-2">
                    <el-button @click="createDialogVisible = false">Đóng</el-button>
                    <el-button v-if="createStep === 0" type="primary" :disabled="!selectedPost" @click="goToReviewStep">Tiếp tục</el-button>
                    <el-button v-if="createStep === 1" type="success" :loading="creating" @click="submitCreateAd">Xác nhận tạo quảng cáo</el-button>
                </div>
            </span>
        </el-dialog>
    </div>
</template>

<script>
export default {
    name: 'FacebookAdsManager',
    data() {
        return {
            loading: false,
            errorMsg: '',
            filter: 'active',
            periodLabel: '7 ngày gần nhất',
            account: {},
            summary: {},
            campaigns: [],
            audiences: [],
            searchQuery: '',
            togglingId: null,

            // Create Ad Dialog
            createDialogVisible: false,
            createStep: 0,
            postsLoading: false,
            posts: [],
            postSearch: '',
            selectedPost: null,
            creating: false,
            adForm: {
                campaign_name: '',
                daily_budget: 90000,
                duration_days: 4,
                custom_audience_id: '',
                age_min: 18,
                age_max: 50,
                gender: 'all',
                advantage_audience: true,
                status: 'PAUSED'
            }
        };
    },
    computed: {
        filteredCampaigns() {
            const q = (this.searchQuery || '').trim().toLowerCase();
            if (!q) return this.campaigns;
            return this.campaigns.filter(c => (c.name || '').toLowerCase().includes(q) || (c.id || '').includes(q));
        },
        filteredPosts() {
            const q = (this.postSearch || '').trim().toLowerCase();
            if (!q) return this.posts;
            return this.posts.filter(p => (p.message || '').toLowerCase().includes(q));
        },
        selectedAudienceName() {
            if (!this.adForm.custom_audience_id) return 'Chạy rộng (Việt Nam)';
            const found = this.audiences.find(a => a.id === this.adForm.custom_audience_id);
            return found ? found.name : this.adForm.custom_audience_id;
        }
    },
    mounted() {
        this.fetchOverview();
    },
    methods: {
        async fetchOverview() {
            this.loading = true;
            this.errorMsg = '';
            try {
                const res = await axios.get('/salev2/api/fb-ads/overview', { params: { filter: this.filter } });
                this.periodLabel = res.data.period_label || '7 ngày gần nhất';
                this.account = res.data.account || {};
                this.summary = res.data.summary_7d || {};
                this.campaigns = res.data.campaigns || [];
                this.audiences = res.data.audiences || [];
            } catch (err) {
                this.errorMsg = (err.response && err.response.data && err.response.data.error) || err.message || 'Lỗi tải dữ liệu quảng cáo';
            } finally {
                this.loading = false;
            }
        },
        async fetchPosts() {
            this.postsLoading = true;
            try {
                const res = await axios.get('/salev2/api/fb-ads/posts');
                this.posts = res.data.posts || [];
            } catch (err) {
                this.$message.error((err.response && err.response.data && err.response.data.error) || 'Không tải được bài viết');
            } finally {
                this.postsLoading = false;
            }
        },
        openCreateDialog() {
            this.createStep = 0;
            this.selectedPost = null;
            this.createDialogVisible = true;
            if (!this.posts.length) {
                this.fetchPosts();
            }
            // Auto-select Lookalike 1% audience if available
            const lal = this.audiences.find(a => a.subtype === 'LOOKALIKE' || (a.name || '').includes('1%'));
            this.adForm.custom_audience_id = lal ? lal.id : '';
        },
        selectPost(post) {
            this.selectedPost = post;
        },
        goToReviewStep() {
            if (!this.selectedPost) return;
            const firstLine = (this.selectedPost.message || '').split('\n')[0].trim().slice(0, 60);
            this.adForm.campaign_name = firstLine ? `Bài viết: "${firstLine}"` : `QC bài viết ${this.selectedPost.id}`;
            this.createStep = 1;
        },
        async submitCreateAd() {
            if (!this.selectedPost) return;
            if (!this.adForm.campaign_name.trim()) {
                this.$message.warning('Vui lòng nhập tên chiến dịch');
                return;
            }
            this.creating = true;
            try {
                const res = await axios.post('/salev2/api/fb-ads/campaigns', {
                    post_id: this.selectedPost.id,
                    campaign_name: this.adForm.campaign_name.trim(),
                    daily_budget: this.adForm.daily_budget,
                    duration_days: this.adForm.duration_days,
                    custom_audience_id: this.adForm.custom_audience_id,
                    age_min: this.adForm.age_min,
                    age_max: this.adForm.age_max,
                    gender: this.adForm.gender,
                    advantage_audience: this.adForm.advantage_audience,
                    status: this.adForm.status
                });
                this.$message.success(`Đã tạo chiến dịch (${res.data.status}) thành công!`);
                this.createDialogVisible = false;
                this.fetchOverview();
            } catch (err) {
                this.$message.error((err.response && err.response.data && err.response.data.error) || 'Tạo quảng cáo thất bại');
            } finally {
                this.creating = false;
            }
        },
        async toggleCampaignStatus(row, newStatus) {
            this.togglingId = row.id;
            try {
                await axios.post(`/salev2/api/fb-ads/campaigns/${row.id}/status`, { status: newStatus });
                row.status = newStatus;
                row.effective_status = newStatus;
                this.$message.success(`Đã chuyển trạng thái sang ${newStatus}`);
            } catch (err) {
                this.$message.error((err.response && err.response.data && err.response.data.error) || 'Cập nhật thất bại');
            } finally {
                this.togglingId = null;
            }
        },
        formatVND(val) {
            const num = Math.round(Number(val) || 0);
            return num.toLocaleString('vi-VN') + ' ₫';
        },
        formatNumber(val) {
            return (Number(val) || 0).toLocaleString('vi-VN');
        },
        formatPct(val) {
            return (Number(val) || 0).toFixed(2) + '%';
        },
        formatDate(str) {
            if (!str) return '';
            const d = new Date(str);
            if (isNaN(d.getTime())) return str;
            return d.toLocaleDateString('vi-VN') + ' ' + d.toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit' });
        },
        statusTagType(st) {
            if (st === 'ACTIVE') return 'success';
            if (st === 'PAUSED' || st === 'COMPLETED') return 'info';
            if (st === 'WITH_ISSUES' || st === 'DISAPPROVED') return 'danger';
            return 'warning';
        },
        statusLabel(st) {
            const map = {
                ACTIVE: 'Đang chạy',
                PAUSED: 'Tạm dừng',
                COMPLETED: 'Đã kết thúc',
                IN_PROCESS: 'Đang xét duyệt',
                WITH_ISSUES: 'Có lỗi',
                CAMPAIGN_PAUSED: 'Chiến dịch dừng'
            };
            return map[st] || st || 'Không rõ';
        },
        efficiencyTagType(eff) {
            if (eff === 'good') return 'success';
            if (eff === 'poor') return 'danger';
            if (eff === 'average') return 'warning';
            return 'info';
        }
    }
};
</script>
