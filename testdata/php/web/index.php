<html><?php
require_once __DIR__ . '/../src/functions.php';
require dirname(__DIR__) . "/bootstrap.php";
include('inc/header.php');
include_once $_SERVER['DOCUMENT_ROOT'] . '/inc/footer.php';
include ROOT . "/inc/missing.php";
include "$page.php";
require 'inc/tpl.html';
require '/var/www/php/web/inc/footer.php';
$db = new Legacy_Db();
Registry::get($db);
