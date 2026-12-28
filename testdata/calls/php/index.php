<?php
require 'lib.php';

use App\Mailer;
use App\Contracts\Transport;

function send(Mailer $m, Transport $t, $x) {
    $m->mail();
    $m->MAIL();
    $t->transmit();
    $x->onlyHere();
    $x->total();
    helper();
    \strlen('a');
    $n = new Mailer();
    $n->mail();
    Mailer::create()->mail();
    (new Cart())->total();
    $f = 'helper';
    $f();
}

send(new Mailer(), null, null);
