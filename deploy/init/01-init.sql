-- k8s-demo 数据库初始化
-- 业务表由各服务启动时自动创建（users / audit_logs），这里只建库
CREATE DATABASE IF NOT EXISTS k8s_demo DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
