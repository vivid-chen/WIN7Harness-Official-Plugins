package registryservice

import (
	"html/template"
	"net/http"
)

type rootSubmission struct {
	ID        string
	PluginID  string
	Version   string
	Status    string
	Approvals int
	Created   string
	Due       string
	Replace   bool
}

type rootView struct {
	LoggedIn    bool
	Login       string
	Reviewer    bool
	GitHub      bool
	Err         string
	Submissions []rootSubmission
}

var rootTemplate = template.Must(template.New("root").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<title>WIN7 Harness Registry</title>
<style>
body{font-family:"Microsoft YaHei UI","Microsoft YaHei",sans-serif;max-width:960px;margin:32px auto;padding:0 16px;color:#1f2937;background:#f8fafc}
h1{font-size:22px} h2{font-size:16px;margin-top:24px}
table{border-collapse:collapse;width:100%;background:#fff;font-size:13px}
th,td{border:1px solid #e5e7eb;padding:6px 8px;text-align:left;vertical-align:top}
th{background:#f1f5f9}
input,button{font:inherit;padding:4px 8px}
button{cursor:pointer}
.err{color:#b91c1c}
.muted{color:#6b7280}
form{display:flex;gap:8px;flex-wrap:wrap;align-items:center}
</style>
</head>
<body>
<h1>WIN7 Harness Registry</h1>
{{if not .LoggedIn}}
  <p>请先登录。</p>
  {{if .GitHub}}
    <p><a href="/auth/github">用 GitHub 登录</a></p>
  {{else}}
    <p class="muted">未配置 GitHub OAuth。请用 Bearer token 调用 API，或配置 GITHUB_CLIENT_ID / GITHUB_CLIENT_SECRET。</p>
  {{end}}
{{else}}
  <p>已登录：<b>{{.Login}}</b>{{if .Reviewer}} <span class="muted">（维护者）</span>{{end}}</p>
  <h2>上传插件</h2>
  <form id="uploadForm" onsubmit="upload(event)">
    <input type="file" name="zip" accept=".zip" required>
    <input type="text" name="notes" placeholder="说明（可选）" size="36">
    <button type="submit">上传</button>
  </form>
  <p class="muted">同版本默认拒绝；维护者可通过 API 的 replace 字段发起显式替换。</p>
  <h2>提交记录</h2>
  {{if .Err}}<p class="err">{{.Err}}</p>{{end}}
  <table>
    <thead><tr><th>ID</th><th>插件</th><th>状态</th><th>批准</th><th>提交时间</th><th>SLA 到期</th><th>类型</th><th>操作</th></tr></thead>
    <tbody>
    {{range .Submissions}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{.PluginID}} {{.Version}}</td>
        <td>{{.Status}}</td>
        <td>{{.Approvals}}</td>
        <td>{{.Created}}</td>
        <td>{{.Due}}</td>
        <td>{{if .Replace}}替换{{end}}</td>
        <td>{{if and $.Reviewer (eq .Status "pending")}}<button onclick="review('{{.ID}}','approve')">通过</button> <button onclick="review('{{.ID}}','reject')">拒绝</button>{{end}}</td>
      </tr>
    {{else}}
      <tr><td colspan="8" class="muted">暂无提交</td></tr>
    {{end}}
    </tbody>
  </table>
{{end}}
<script>
async function upload(e){
  e.preventDefault();
  const f=document.getElementById('uploadForm');
  const r=await fetch('/api/v1/submissions',{method:'POST',body:new FormData(f)});
  if(!r.ok){alert('上传失败：'+await r.text());return}
  location.reload();
}
async function review(id,decision){
  const reason=prompt(decision==='approve'?'批准原因（可选）':'拒绝原因');
  if(reason===null)return;
  const r=await fetch('/api/v1/submissions/'+encodeURIComponent(id)+'/review',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({decision:decision,reason:reason})});
  if(!r.ok){alert('操作失败：'+await r.text());return}
  location.reload();
}
</script>
</body>
</html>
`))

func (s *Service) renderRoot(w http.ResponseWriter, r *http.Request) {
	login, reviewer, ok := s.currentUser(r)
	view := rootView{LoggedIn: ok, Login: login, Reviewer: reviewer, GitHub: s.opts.GitHubID != ""}
	if ok {
		list, err := s.listSubmissions(login, reviewer)
		if err != nil {
			view.Err = err.Error()
		} else {
			for _, sub := range list {
				view.Submissions = append(view.Submissions, rootSubmission{
					ID: sub.ID, PluginID: sub.PluginID, Version: sub.Version,
					Status: sub.Status, Approvals: distinctApprovals(sub.Reviews),
					Created: sub.CreatedAt, Due: sub.DueAt, Replace: sub.Replace,
				})
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := rootTemplate.Execute(w, view); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
