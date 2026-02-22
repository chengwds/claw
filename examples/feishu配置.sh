# 设置环境变量
export FEISHU_APP_ID="cli_a90801b659381bb5"
export FEISHU_APP_SECRET="mciz8dQxHMsoAEytLPGkZbbgnuBFQDiN"
export FEISHU_ENCRYPT_KEY="your_encrypt_key"        # 可选
export FEISHU_VERIFICATION_TOKEN="your_token"       # 可选


# 运行示例
go run examples/feishu_websocket_example.go

# 配置 Git
git config --global user.name "cheng1196@qq.com"
git config --global user.email "cheng1196@qq.com"
# 在当前目录创建新仓库
git init

# 查看当前状态
git status

# 添加文件到暂存区
git add 文件名        # 添加单个文件
git add .            # 添加所有文件

# 提交更改
git commit -m "提交说明"

# 查看提交历史
git log

# 查看分支
git branch

# 创建新分支
git branch 分支名

# 切换分支
git checkout 分支名
# 或
git switch 分支名

# 创建并切换分支
git checkout -b 新分支名