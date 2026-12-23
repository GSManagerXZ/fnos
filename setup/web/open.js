// ready 态同源脚本：仅按当前主机和模板提供的端口进入原版面板，不读取查询参数或表单。
(function () {
  "use strict";

  var script = document.currentScript;
  if (!script) {
    return;
  }
  var portText = script.getAttribute("data-panel-port") || "";
  if (!/^[0-9]{1,5}$/.test(portText)) {
    return;
  }
  var port = parseInt(portText, 10);
  if (port < 1024 || port > 65535) {
    return;
  }
  var host = location.hostname;
  if (!host) {
    return;
  }
  // IPv6 主机名可能不带方括号。
  if (host.indexOf(":") !== -1 && host.charAt(0) !== "[") {
    host = "[" + host + "]";
  }
  location.replace("http://" + host + ":" + port + "/");
})();
