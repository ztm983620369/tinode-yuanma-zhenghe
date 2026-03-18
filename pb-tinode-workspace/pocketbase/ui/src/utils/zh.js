const exactMap = {
    "PocketBase": "PocketBase",
    "Collections": "集合",
    "Logs": "日志",
    "Settings": "设置",
    "Manage superusers": "管理超级管理员",
    "Logout": "退出登录",
    "Logged superuser menu": "超级管理员菜单",
    "Superuser login": "超级管理员登录",
    "Invalid login credentials.": "登录凭据无效。",
    "Password": "密码",
    "Forgotten password?": "忘记密码？",
    "Next": "下一步",
    "Login": "登录",
    "Email": "邮箱",
    "Identity": "身份标识",
    "Request password reset": "请求重置密码",
    "Confirm password reset": "确认重置密码",
    "Collections API": "集合 API",
    "Application": "应用",
    "Storage": "存储",
    "Mail settings": "邮件设置",
    "Import collections": "导入集合",
    "Export collections": "导出集合",
    "Backups": "备份",
    "Crons": "计划任务",
    "Search": "搜索",
    "Filter": "筛选",
    "Create": "创建",
    "Edit": "编辑",
    "Delete": "删除",
    "Cancel": "取消",
    "Save": "保存",
    "Reset": "重置",
    "Refresh": "刷新",
    "Close": "关闭",
    "Open": "打开",
    "Copy": "复制",
    "Generate": "生成",
    "Docs": "文档",
    "Releases": "版本发布",
    "No": "否",
    "Yes": "是",
    "Release": "版本发布",
    "Loading": "加载中",
    "Loading...": "加载中...",
    "More": "更多",
    "Actions": "操作",
    "Details": "详情",
    "View": "查看",
    "New": "新建",
    "Add": "添加",
    "Remove": "移除",
    "Update": "更新",
    "Preview": "预览",
    "Status": "状态",
    "Success": "成功",
    "Error": "错误",
    "Warning": "警告",
    "Info": "信息",
    "Enabled": "已启用",
    "Disabled": "已禁用",
    "Name": "名称",
    "Type": "类型",
    "System": "系统",
    "Fields": "字段",
    "Rules": "规则",
    "Indexes": "索引",
    "Query": "查询",
    "Documentation": "文档",
    "Auth": "认证",
    "Password auth": "密码认证",
    "OAuth2": "OAuth2",
    "OTP": "一次性密码",
    "MFA": "多因素认证",
    "Options": "选项",
    "Token": "令牌",
    "Secret": "密钥",
    "Public": "公开",
    "Private": "私有",
    "Required": "必填",
    "Optional": "可选",
    "Verified": "已验证",
    "Hidden": "隐藏",
    "Default": "默认",
    "Record": "记录",
    "Records": "记录",
    "File": "文件",
    "Files": "文件",
    "Upload": "上传",
    "Download": "下载",
    "Import": "导入",
    "Export": "导出",
    "Restore": "恢复",
    "Profile": "配置",
    "Dashboard": "控制面板",
    "The requested resource wasn't found.": "请求的资源不存在。",
    "API is healthy.": "API 状态正常。",
    "Only superusers can perform this action.": "只有超级管理员可以执行此操作。",
    "Failed to authenticate.": "认证失败。",
    "An error occurred while loading the submitted data.": "加载提交数据时出错。",
    "An error occurred while validating the submitted data.": "校验提交数据时出错。",
    "Successfully set a new superuser password.": "已成功设置新的超级管理员密码。",
    "Successfully requested password reset.": "已成功发起密码重置请求。",
    "Failed to refresh the existing auth token:": "刷新现有认证令牌失败：",
};

const fragmentMap = [
    ["Superuser", "超级管理员"],
    ["superuser", "超级管理员"],
    ["password reset", "密码重置"],
    ["password", "密码"],
    ["identity", "身份标识"],
    ["email visibility", "邮箱可见性"],
    ["email", "邮箱"],
    ["collections", "集合"],
    ["collection", "集合"],
    ["records", "记录"],
    ["record", "记录"],
    ["fields", "字段"],
    ["field", "字段"],
    ["indexes", "索引"],
    ["index", "索引"],
    ["rules", "规则"],
    ["rule", "规则"],
    ["option", "选项"],
    ["options", "选项"],
    ["settings", "设置"],
    ["setting", "设置"],
    ["storage", "存储"],
    ["backups", "备份"],
    ["backup", "备份"],
    ["restore", "恢复"],
    ["import", "导入"],
    ["export", "导出"],
    ["create", "创建"],
    ["update", "更新"],
    ["edit", "编辑"],
    ["delete", "删除"],
    ["save", "保存"],
    ["cancel", "取消"],
    ["close", "关闭"],
    ["search", "搜索"],
    ["filter", "筛选"],
    ["refresh", "刷新"],
    ["copy", "复制"],
    ["generate", "生成"],
    ["docs", "文档"],
    ["releases", "版本发布"],
    ["release", "版本发布"],
    ["actions", "操作"],
    ["details", "详情"],
    ["view", "查看"],
    ["new", "新建"],
    ["add", "添加"],
    ["remove", "移除"],
    ["preview", "预览"],
    ["status", "状态"],
    ["success", "成功"],
    ["error", "错误"],
    ["warning", "警告"],
    ["info", "信息"],
    ["token", "令牌"],
    ["secret", "密钥"],
    ["enabled", "已启用"],
    ["disabled", "已禁用"],
    ["required", "必填"],
    ["optional", "可选"],
    ["verified", "已验证"],
    ["hidden", "隐藏"],
    ["public", "公开"],
    ["private", "私有"],
    ["application", "应用"],
    ["logs", "日志"],
    ["log", "日志"],
    ["mail", "邮件"],
    ["name", "名称"],
    ["type", "类型"],
    ["system", "系统"],
    ["dashboard", "控制面板"],
];

const attributeNames = ["placeholder", "title", "aria-label", "alt"];
const skipTags = new Set(["SCRIPT", "STYLE", "PRE", "CODE", "TEXTAREA"]);

function replaceCaseInsensitive(text, search, replacement) {
    return text.replace(new RegExp(escapeRegExp(search), "gi"), (match) => {
        if (match.toUpperCase() === match) {
            return replacement.toUpperCase();
        }
        if (match[0] === match[0].toUpperCase()) {
            return replacement[0].toUpperCase() + replacement.slice(1);
        }
        return replacement;
    });
}

function escapeRegExp(text) {
    return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function shouldSkipText(text) {
    const trimmed = text.trim();
    if (!trimmed) {
        return true;
    }

    if (/^[A-Za-z0-9_./:#=-]+$/.test(trimmed) && (trimmed.includes("/") || trimmed.includes("_"))) {
        return true;
    }

    return false;
}

function hasSkippedAncestor(node) {
    let parent = node?.parentElement;
    while (parent) {
        if (skipTags.has(parent.tagName)) {
            return true;
        }

        if (parent.className && typeof parent.className === "string") {
            if (
                parent.className.includes("cm-") ||
                parent.className.includes("code-toolbar") ||
                parent.className.includes("language-")
            ) {
                return true;
            }
        }

        parent = parent.parentElement;
    }

    return false;
}

export function translateText(input) {
    if (typeof input !== "string") {
        return input;
    }

    const trimmed = input.trim();
    if (!trimmed) {
        return input;
    }

    let result = input;

    if (exactMap[trimmed]) {
        return input.replace(trimmed, exactMap[trimmed]);
    }

    for (const [search, replacement] of fragmentMap) {
        result = replaceCaseInsensitive(result, search, replacement);
    }

    return result;
}

function translateNodeText(node) {
    if (!node || node.nodeType !== Node.TEXT_NODE) {
        return;
    }

    if (hasSkippedAncestor(node) || shouldSkipText(node.textContent || "")) {
        return;
    }

    const translated = translateText(node.textContent);
    if (translated !== node.textContent) {
        node.textContent = translated;
    }
}

function translateElementAttributes(element) {
    if (!element || element.nodeType !== Node.ELEMENT_NODE) {
        return;
    }

    if (skipTags.has(element.tagName)) {
        return;
    }

    for (const attr of attributeNames) {
        const value = element.getAttribute(attr);
        if (!value) {
            continue;
        }

        const translated = translateText(value);
        if (translated !== value) {
            element.setAttribute(attr, translated);
        }
    }
}

function translateTree(root) {
    if (!root) {
        return;
    }

    if (root.nodeType === Node.TEXT_NODE) {
        translateNodeText(root);
        return;
    }

    if (root.nodeType !== Node.ELEMENT_NODE && root.nodeType !== Node.DOCUMENT_FRAGMENT_NODE) {
        return;
    }

    if (root.nodeType === Node.ELEMENT_NODE) {
        translateElementAttributes(root);
    }

    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let current = walker.currentNode;
    while (current) {
        if (current.nodeType === Node.TEXT_NODE) {
            translateNodeText(current);
        } else if (current.nodeType === Node.ELEMENT_NODE) {
            translateElementAttributes(current);
        }
        current = walker.nextNode();
    }
}

export function installChineseDOMTranslator() {
    document.documentElement.lang = "zh-CN";

    const watchedAttributes = ["title", "placeholder", "aria-label", "alt"];
    const queuedNodes = new Set();
    let scheduled = false;
    let processing = false;
    let observer = null;

    const startObserver = () => {
        observer && observer.observe(document.documentElement, {
            subtree: true,
            childList: true,
            characterData: true,
            attributes: true,
            attributeFilter: watchedAttributes,
        });
    };

    const stopObserver = () => {
        observer && observer.disconnect();
    };

    const flush = () => {
        scheduled = false;
        if (processing) {
            return;
        }

        processing = true;
        stopObserver();

        if (queuedNodes.size === 0) {
            queuedNodes.add(document.body);
        }

        for (const node of queuedNodes) {
            translateTree(node);
        }
        queuedNodes.clear();

        if (typeof document.title === "string") {
            document.title = translateText(document.title);
        }

        processing = false;
        startObserver();
    };

    const schedule = (node) => {
        if (node) {
            queuedNodes.add(node.nodeType === Node.TEXT_NODE ? node.parentNode || node : node);
        }

        if (scheduled) {
            return;
        }

        scheduled = true;
        requestAnimationFrame(flush);
    };

    observer = new MutationObserver((mutations) => {
        if (processing) {
            return;
        }

        for (const mutation of mutations) {
            if (mutation.type === "characterData") {
                schedule(mutation.target);
                continue;
            }

            if (mutation.type === "attributes") {
                schedule(mutation.target);
                continue;
            }

            for (const node of mutation.addedNodes) {
                schedule(node);
            }
        }
    });

    const start = () => {
        schedule(document.body);
        startObserver();
    };

    if (document.readyState === "loading") {
        document.addEventListener("DOMContentLoaded", start, { once: true });
    } else {
        start();
    }
}
