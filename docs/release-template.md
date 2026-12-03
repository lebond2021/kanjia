# 发布说明模板

默认发布说明。发版时用 `-NotesFile` 指向一个写好的 Markdown 覆盖它。

## 本次变更

- 说明这一版改了什么、为什么改
- 影响面：配置项、接口、界面
- 升级注意：需要重建镜像 / 需要改 `config.yaml` 的地方

## 资产

- `kanjiad-linux-amd64`：linux/amd64 单文件二进制
- `kanjiad-linux-amd64.sha256`：校验和

升级：`scripts/build.ps1` → `py -3 scripts/deploy.py --password <ssh密码> --docker`。
