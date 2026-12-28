<?php
namespace {
    function helper() {}
}

namespace App {
    abstract class Base {
        public function __construct() { $this->boot(); }
        protected function boot() {}
        public static function create() { return new static(); }
        abstract function log();
    }
    class Mailer extends Base {
        private Queue $queue;
        public function __construct() { parent::__construct(); self::check(); }
        public function mail() { $this->boot(); $this->queue->push(1); static::check(); }
        static function check() {}
        function log() {}
    }
    class Queue {
        function push($x) {}
        function onlyHere() {}
    }
    class Smtp implements Contracts\Transport {
        function transmit() {}
    }
}

namespace App\Contracts {
    interface Transport { function transmit(); }
}
