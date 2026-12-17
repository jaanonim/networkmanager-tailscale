package main

import "github.com/godbus/dbus/v5"

type introspection struct{}

func (introspection) Introspect() (string, *dbus.Error) {
	return `<node>
<interface name="org.freedesktop.NetworkManager.VPN.Plugin">
<method name="Connect"><arg type="a{sa{sv}}" direction="in"/></method>
<method name="ConnectInteractive"><arg type="a{sa{sv}}" direction="in"/><arg type="a{sv}" direction="in"/></method>
<method name="NeedSecrets"><arg type="a{sa{sv}}" direction="in"/><arg type="s" direction="out"/></method>
<method name="Disconnect"/>
<method name="NewSecrets"><arg type="a{sa{sv}}" direction="in"/></method>
<method name="SetConfig"><arg type="a{sv}" direction="in"/></method>
<method name="SetIp4Config"><arg type="a{sv}" direction="in"/></method>
<method name="SetIp6Config"><arg type="a{sv}" direction="in"/></method>
<method name="SetFailure"><arg type="s" direction="in"/></method>
<property name="State" type="u" access="read"/>
<signal name="StateChanged"><arg type="u"/></signal>
<signal name="Failure"><arg type="u"/></signal>
<signal name="Config"><arg type="a{sv}"/></signal>
</interface>
<interface name="org.freedesktop.DBus.Properties">
<method name="Get"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="out"/></method>
<method name="GetAll"><arg type="s" direction="in"/><arg type="a{sv}" direction="out"/></method>
<method name="Set"><arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="v" direction="in"/></method>
<signal name="PropertiesChanged"><arg type="s"/><arg type="a{sv}"/><arg type="as"/></signal>
</interface>
<interface name="org.freedesktop.DBus.Introspectable"><method name="Introspect"><arg type="s" direction="out"/></method></interface>
</node>`, nil
}
